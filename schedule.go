package main

import (
	"errors"
	"time"
)

type Schedule struct {
	IgnoreEnabled          bool
	IgnoreStart, IgnoreEnd string
}

var suggestedSchedule = Schedule{IgnoreStart: "00:55", IgnoreEnd: "01:10"}

func (s Schedule) validate() error {
	if !s.IgnoreEnabled {
		return nil
	}
	for _, value := range []string{s.IgnoreStart, s.IgnoreEnd} {
		if _, err := time.Parse("15:04", value); err != nil || len(value) != 5 {
			return errors.New("请填写有效的忽略时间（HH:MM）")
		}
	}
	if s.IgnoreStart == s.IgnoreEnd {
		return errors.New("开始和结束时间不能相同")
	}
	return nil
}

func (s Schedule) active(t time.Time) bool {
	if !s.IgnoreEnabled {
		return false
	}
	hm := t.Format("15:04")
	if s.IgnoreStart > s.IgnoreEnd {
		return hm >= s.IgnoreStart || hm < s.IgnoreEnd
	}
	return hm >= s.IgnoreStart && hm < s.IgnoreEnd
}

// Walk real minutes so a skipped or repeated local hour is handled correctly.
func (s Schedule) boundary(t time.Time) time.Time {
	if !s.IgnoreEnabled {
		return time.Time{}
	}
	active := s.active(t)
	next := t.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 26*60; i++ {
		if s.active(next) != active {
			return next
		}
		next = next.Add(time.Minute)
	}
	return next
}

const ignored = "每日忽略时段"

// Called with the app lock held. Keep the previous arming state, but never
// resume a countdown or reuse a probe from before the window.
func (a *App) enterIgnore() {
	if a.state.Status == ignored {
		return
	}
	a.state.clear()
	a.state.Status = ignored
	a.report = Report{}
	a.save("state", a.state)
	a.event("进入每日忽略时段，停止探测和自动关机")
}
