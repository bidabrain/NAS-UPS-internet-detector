package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Schedule
	GatewayMethod                                           string
	Normal, Fast, Failures, Recovery, Delay, Timeout, Grace int
	Mode, Targets, Gateway, LAN, Devices, Webhook           string
	Auto, Dry, Watch                                        bool
}

var defaults = Config{Schedule: suggestedSchedule, GatewayMethod: "auto", Normal: 300, Fast: 10, Failures: 3, Recovery: 2, Delay: 60, Timeout: 3, Grace: 120, Mode: "both", Targets: "223.5.5.5\n119.29.29.29\n1.1.1.1", Dry: true, Watch: true}

func validURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil
}
func ipv4(s string) bool { return net.ParseIP(s).To4() != nil }
func (c Config) validate() error {
	if err := c.Schedule.validate(); err != nil {
		return err
	}
	for _, v := range []int{c.Normal, c.Fast, c.Failures, c.Recovery, c.Delay, c.Timeout, c.Grace} {
		if v < 1 || v > 86400 {
			return errors.New("时间与次数必须在 1 至 86400 之间")
		}
	}
	if c.Timeout > 30 || c.Failures > 100 || c.Recovery > 100 || c.Fast > c.Normal {
		return errors.New("超时最多 30 秒，次数最多 100 次，快速间隔不能超过正常间隔")
	}
	switch c.Mode {
	case "both", "internet", "gateway", "any":
	default:
		return errors.New("未知检测策略")
	}
	switch c.GatewayMethod {
	case "", "auto", "ping", "arp":
	default:
		return errors.New("未知网关检测方式")
	}
	if c.Gateway != "" && !ipv4(c.Gateway) {
		return errors.New("网关需要 IPv4 地址")
	}
	if c.Webhook != "" && !validURL(c.Webhook) {
		return errors.New("通知地址无效")
	}
	ts := strings.Fields(c.Targets + " " + c.LAN)
	if len(ts) > 24 || len(strings.Fields(c.Targets)) == 0 {
		return errors.New("至少一个公网目标，合计最多 24 个")
	}
	for _, s := range ts {
		if ipv4(s) || validURL(s) || strings.HasPrefix(s, "dns:") && ipv4(s[4:]) {
			continue
		}
		h, p, e := net.SplitHostPort(s)
		n, _ := strconv.Atoi(p)
		if e != nil || !ipv4(h) || n < 1 || n > 65535 {
			return fmt.Errorf("目标格式错误 %s", s)
		}
	}
	return nil
}

type State struct {
	Bad, Good             int
	Deadline, Pause, Last int64
	Armed, Done           bool
	Boot, Status          string
}

func (s *State) clear() { s.Bad = 0; s.Good = 0; s.Deadline = 0; s.Done = false }
func (s *State) step(c Config, verdict string, now int64) bool {
	s.Last = now
	if s.Pause > now {
		s.clear()
		s.Status = "维护暂停"
		return false
	}
	if verdict == "unknown" {
		s.clear()
		s.Status = "检测不可用"
		return false
	}
	if verdict != "bad" {
		s.Armed = true
		if s.Deadline > 0 || s.Done {
			s.Good++
			if s.Good < c.Recovery {
				s.Status = "恢复确认"
				return false
			}
		}
		s.clear()
		s.Status = "正常"
		if verdict == "offline" {
			s.Status = "互联网异常"
		}
		return false
	}
	if !s.Armed {
		s.Status = "等待首次联网"
		return false
	}
	if s.Done {
		s.Good = 0
		if c.Auto && !c.Dry {
			s.Status = "已提交关机请求"
		} else {
			s.Status = "模拟关机"
		}
		return false
	}
	s.Good = 0
	s.Bad++
	if s.Bad < c.Failures {
		s.Status = "疑似断电"
		return false
	}
	if s.Deadline == 0 {
		s.Deadline = now + int64(c.Delay)
	}
	s.Status = "关机倒计时"
	if now < s.Deadline {
		return false
	}
	s.Done = true
	s.Deadline = 0
	s.Status = "模拟关机"
	if !c.Dry && c.Auto {
		s.Status = "请求关机"
		return true
	}
	return false
}
func (s State) wait(c Config) time.Duration {
	n := int64(c.Normal)
	if s.Bad > 0 || s.Status == "检测不可用" || s.Status == "互联网异常" || !s.Armed {
		n = int64(c.Fast)
	}
	if d := s.Deadline - time.Now().Unix(); s.Deadline > 0 && s.Good == 0 && d < n {
		n = max(1, d)
	}
	return time.Duration(n) * time.Second
}
