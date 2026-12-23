package main

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Both probes share the scan deadline. Measure response time independently
// so a silent ICMP endpoint does not inflate the ARP latency.
func gatewayProbe(ctx context.Context, r Result, timeout int) Result {
	methods := []string{"Ping", "ARP"}
	switch r.Method {
	case "ping":
		methods = methods[:1]
	case "arp":
		methods = methods[1:]
	}
	parts := make([]Result, len(methods))
	var wg sync.WaitGroup
	for i, method := range methods {
		wg.Go(func() {
			parts[i] = gatewayAttempt(ctx, method, r.Device, r.Target, timeout)
		})
	}
	wg.Wait()
	return mergeGateway(r, parts)
}

func gatewayAttempt(ctx context.Context, method, dev, target string, timeout int) Result {
	r := Result{Method: method}
	seconds := strconv.Itoa(timeout)
	var cmd *exec.Cmd
	if method == "ARP" {
		cmd = exec.CommandContext(ctx, "arping", "-q", "-f", "-c", "1", "-I", dev, "-w", seconds, target)
	} else {
		cmd = exec.CommandContext(ctx, "ping", "-n", "-q", "-c", "1", "-I", dev, "-W", seconds, target)
	}
	start := time.Now()
	out, err := cmd.CombinedOutput()
	r.MS = time.Since(start).Milliseconds()
	switch {
	case err == nil:
		r.OK = true
	case cmd.ProcessState == nil:
		r.Error, r.Detail = true, err.Error()
	case cmd.ProcessState.ExitCode() == 1 || ctx.Err() != nil:
		r.Detail = "未收到响应"
	default:
		r.Error = true
		r.Detail = strings.TrimSpace(string(out))
		if r.Detail == "" {
			r.Detail = err.Error()
		}
	}
	return r
}

func mergeGateway(r Result, parts []Result) Result {
	var attempted, successful, notes []string
	for _, p := range parts {
		attempted = append(attempted, p.Method)
		if p.OK {
			successful = append(successful, p.Method)
			if !r.OK || p.MS < r.MS {
				r.MS = p.MS
			}
			r.OK = true
		} else {
			r.Error = r.Error || p.Error
			notes = append(notes, p.Method+" "+p.Detail)
		}
	}
	if r.OK {
		r.Error = false
		r.Method = strings.Join(successful, " + ")
	} else {
		r.Method = strings.Join(attempted, " + ")
	}
	r.Detail = strings.Join(notes, " · ")
	return r
}
