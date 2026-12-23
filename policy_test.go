package main

import "testing"

func TestFailuresMustBeConsecutive(t *testing.T) {
	s := State{Armed: true}
	for i, verdict := range []string{"bad", "bad", "ok", "bad"} {
		s.step(defaults, verdict, int64(i*10))
	}
	if s.Bad != 1 || s.Deadline != 0 {
		t.Fatal("isolated failures started a countdown")
	}
}

func TestLinks(t *testing.T) {
	c := defaults
	good := Result{Group: "公网", Device: "eth0", OK: true}
	bad := Result{Group: "公网", Device: "wlan0"}
	gw := Result{Group: "网关", OK: true}
	for _, x := range []struct {
		r    []Result
		want string
	}{
		{[]Result{good, bad}, "ok"}, {[]Result{bad, gw}, "offline"}, {[]Result{bad}, "unknown"},
		{[]Result{bad, {Group: "网关"}}, "bad"}, {[]Result{bad, {Group: "网关", Error: true}}, "unknown"},
		{[]Result{bad, {Group: "局域网", OK: true}}, "ok"},
	} {
		if got := classify(c, x.r); got != x.want {
			t.Fatal(got, x.want)
		}
	}
}
func TestState(t *testing.T) {
	c := defaults
	c.Auto = true
	c.Dry = false
	var s State
	for i := int64(0); i < 300; i += 10 {
		if s.step(c, "bad", i) || s.Bad != 0 {
			t.Fatal("unarmed")
		}
	}
	s.step(c, "ok", 300)
	for i := int64(310); i < 390; i += 10 {
		if s.step(c, "bad", i) {
			t.Fatal("early")
		}
	}
	a, b, d := s, s, s
	if !s.step(c, "bad", 390) || s.step(c, "bad", 400) {
		t.Fatal("once")
	}
	a.step(c, "ok", 390)
	a.step(c, "ok", 400)
	if a.Deadline != 0 || a.Bad != 0 {
		t.Fatal("recovery")
	}
	b.Pause = 500
	if b.step(c, "bad", 390) || b.Deadline != 0 {
		t.Fatal("pause")
	}
	c.Dry = true
	if d.step(c, "bad", 390) || !d.Done {
		t.Fatal("simulation")
	}
}
func TestValidation(t *testing.T) {
	c := defaults
	c.Targets += " 1.1.1.1:443 dns:223.5.5.5 https://example.com"
	if e := c.validate(); e != nil {
		t.Fatal(e)
	}
	c.Targets = "--help"
	if c.validate() == nil {
		t.Fatal("invalid target")
	}
}
