package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Port struct {
	Name, IP, Gateway string
	Up, Selected      bool
}
type Result struct {
	Method, Detail        string
	Device, Group, Target string
	OK, Error             bool
	MS                    int64
}
type Report struct {
	Ports   []Port
	Results []Result
	Verdict string
}

func ports(ctx context.Context, c Config) ([]Port, bool) {
	var a []struct {
		Ifname string
		Flags  []string
		Addr   []struct{ Local string } `json:"addr_info"`
	}
	var routes []struct{ Dev, Gateway string }
	x, e := exec.CommandContext(ctx, "ip", "-j", "addr").Output()
	y, f := exec.CommandContext(ctx, "ip", "-j", "-4", "route", "show", "default").Output()
	if e != nil || f != nil || json.Unmarshal(x, &a) != nil || json.Unmarshal(y, &routes) != nil {
		return nil, false
	}
	var out []Port
	for _, i := range a {
		n := i.Ifname
		if n == "lo" || strings.HasPrefix(n, "veth") || strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "br-") && len(n) == 15 {
			continue
		}
		p := Port{Name: n, Up: slices.Contains(i.Flags, "LOWER_UP")}
		for _, addr := range i.Addr {
			if ipv4(addr.Local) {
				p.IP = addr.Local
				break
			}
		}
		for _, r := range routes {
			if r.Dev == n {
				p.Gateway = r.Gateway
				break
			}
		}
		p.Selected = c.Devices == "" || slices.Contains(strings.Fields(c.Devices), n)
		if c.Gateway != "" {
			p.Gateway = c.Gateway
		}
		out = append(out, p)
	}
	return out, true
}
func probe(ctx context.Context, r Result, timeout int) Result {
	if r.Group == "网关" {
		return gatewayProbe(ctx, r, timeout)
	}
	switch {
	case ipv4(r.Target):
		r.Method = "Ping"
	case strings.HasPrefix(r.Target, "dns:"):
		r.Method = "DNS"
	case validURL(r.Target):
		r.Method = strings.ToUpper(strings.SplitN(r.Target, ":", 2)[0])
	default:
		r.Method = "TCP"
	}
	start := time.Now()
	ok, invalid := check(ctx, r.Device, r.Target, timeout)
	r.OK = ok
	r.Error = invalid
	r.MS = time.Since(start).Milliseconds()
	return r
}
func check(ctx context.Context, dev, t string, timeout int) (bool, bool) {
	if ipv4(t) {
		out, e := exec.CommandContext(ctx, "ping", "-n", "-c", "1", "-I", dev, "-W", strconv.Itoa(timeout), t).CombinedOutput()
		msg := strings.ToLower(string(out))
		return e == nil, strings.Contains(msg, "permission denied") || strings.Contains(msg, "not permitted") || e != nil && len(out) == 0 && ctx.Err() == nil
	}
	invalid := false
	var mu sync.Mutex
	d := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		e := raw.Control(func(fd uintptr) {
			err = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, dev)
		})
		if e != nil {
			err = e
		}
		if err != nil {
			mu.Lock()
			invalid = true
			mu.Unlock()
		}
		return err
	}}
	var ok bool
	switch {
	case strings.HasPrefix(t, "dns:"):
		resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, t[4:]+":53")
		}}
		ips, e := resolver.LookupIP(ctx, "ip4", "example.com")
		ok = e == nil && len(ips) > 0
	case validURL(t):
		tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, a string) (net.Conn, error) { return d.DialContext(ctx, "tcp4", a) }}
		req, e := http.NewRequestWithContext(ctx, "GET", t, nil)
		if e != nil {
			return false, true
		}
		resp, e := tr.RoundTrip(req)
		if e == nil {
			resp.Body.Close()
			ok = resp.StatusCode < 500
		}
	default:
		conn, e := d.DialContext(ctx, "tcp4", t)
		if e == nil {
			conn.Close()
			ok = true
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return ok, invalid
}
func classify(c Config, rs []Result) string {
	var internet, gateway, lan, hasGW, invalid bool
	for _, r := range rs {
		invalid = invalid || r.Error
		switch r.Group {
		case "公网":
			internet = internet || r.OK
		case "网关":
			gateway = gateway || r.OK
			hasGW = true
		case "局域网":
			lan = lan || r.OK
		}
	}
	if lan || internet && c.Mode != "gateway" && c.Mode != "any" {
		return "ok"
	}
	if invalid || !hasGW && c.Mode != "internet" {
		return "unknown"
	}
	bad := !internet && !gateway
	switch c.Mode {
	case "internet":
		bad = !internet
	case "gateway":
		bad = !gateway
	case "any":
		bad = !internet || !gateway
	}
	if bad {
		return "bad"
	}
	if !internet {
		return "offline"
	}
	return "ok"
}
func scan(parent context.Context, c Config) Report {
	ps, valid := ports(parent, c)
	rep := Report{Ports: ps, Verdict: "unknown"}
	if !valid {
		return rep
	}
	connected := false
	for _, p := range ps {
		if !p.Selected || !p.Up || p.IP == "" {
			continue
		}
		connected = true
		for group, targets := range map[string]string{"公网": c.Targets, "网关": p.Gateway, "局域网": c.LAN} {
			for _, t := range strings.Fields(targets) {
				rep.Results = append(rep.Results, Result{Device: p.Name, Group: group, Target: t, Method: c.GatewayMethod})
			}
		}
	}
	if !connected {
		// Only previously armed state can start a countdown on total link loss.
		if c.Devices == "" || slices.ContainsFunc(ps, func(p Port) bool { return p.Selected }) {
			rep.Verdict = "bad"
		}
		return rep
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(c.Timeout)*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, r := range rep.Results {
		wg.Go(func() { rep.Results[i] = probe(ctx, r, c.Timeout) })
	}
	wg.Wait()
	rep.Verdict = classify(c, rep.Results)
	return rep
}
func monitorLinks(signal func()) {
	for {
		cmd := exec.Command("ip", "monitor", "link", "address", "route")
		pipe, e := cmd.StdoutPipe()
		if e == nil && cmd.Start() == nil {
			lines := bufio.NewScanner(pipe)
			for lines.Scan() {
				signal()
			}
			pipe.Close()
			cmd.Wait()
		}
		log.Print("ip monitor stopped; retrying")
		time.Sleep(10 * time.Second)
	}
}
