package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/godbus/dbus/v5"
	"golang.org/x/crypto/bcrypt"
	"log"
	_ "modernc.org/sqlite"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

var version, revision, built = "dev", "local", "unknown"

type Event struct {
	Time    int64
	Message string
}
type App struct {
	sync.Mutex
	db            *sql.DB
	config        Config
	state         State
	report        Report
	events        []Event
	version       int
	wake          chan struct{}
	grace         int64
	session       string
	expires, next time.Time
}

func token() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func (a *App) save(key string, v any) {
	b, e := json.Marshal(v)
	if e != nil {
		log.Fatal(e)
	}
	if _, e = a.db.Exec("INSERT OR REPLACE INTO kv VALUES(?,?)", key, b); e != nil {
		log.Fatal(e)
	}
}
func (a *App) read(key string, v any) bool {
	var b []byte
	e := a.db.QueryRow("SELECT value FROM kv WHERE key=?", key).Scan(&b)
	if errors.Is(e, sql.ErrNoRows) {
		return false
	}
	if e != nil {
		log.Fatal(e)
	}
	if e = json.Unmarshal(b, v); e != nil {
		log.Fatal(e)
	}
	return true
}
func (a *App) event(msg string) {
	log.Print(msg)
	ev := Event{time.Now().Unix(), msg}
	a.events = append([]Event{ev}, a.events...)
	a.events = a.events[:min(len(a.events), 300)]
	a.save("events", a.events)
	if a.config.Webhook != "" {
		if _, err := a.db.Exec("INSERT INTO queue(body) VALUES(?)", msg); err != nil {
			log.Print(err)
		}
	}
}
func (a *App) notifications() {
	for range time.Tick(15 * time.Second) {
		a.Lock()
		url := a.config.Webhook
		a.Unlock()
		if url == "" {
			continue
		}
		var id int
		var msg string
		if a.db.QueryRow("SELECT id,body FROM queue ORDER BY id LIMIT 1").Scan(&id, &msg) != nil {
			continue
		}
		b, _ := json.Marshal(map[string]string{"text": "UPS-Net-Guard · " + msg})
		client := http.Client{Timeout: 5 * time.Second}
		resp, e := client.Post(url, "application/json", bytes.NewReader(b))
		if e == nil {
			resp.Body.Close()
			if resp.StatusCode/100 == 2 {
				a.db.Exec("DELETE FROM queue WHERE id=?", id)
			}
		}
	}
}
func power(off bool, schedule Schedule) string {
	conn, e := dbus.ConnectSystemBus()
	if e != nil {
		return e.Error()
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	obj := conn.Object("org.freedesktop.login1", "/org/freedesktop/login1")
	const prefix = "org.freedesktop.login1.Manager."
	var answer string
	if e = obj.CallWithContext(ctx, prefix+"CanPowerOff", 0).Store(&answer); e != nil {
		return e.Error()
	}
	if off && answer == "yes" {
		if schedule.active(time.Now()) {
			return ignored
		}
		if e = obj.CallWithContext(ctx, prefix+"PowerOff", 0, false).Err; e != nil {
			return e.Error()
		}
		return "已提交关机请求"
	}
	return answer
}
func (a *App) signal() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}
func (a *App) loop() {
	for {
		a.Lock()
		c, v := a.config, a.version
		start := time.Now()
		boundary := c.boundary(start)
		if c.active(start) {
			a.enterIgnore()
			a.Unlock()
			timer := time.NewTimer(time.Until(boundary))
			select {
			case <-timer.C:
			case <-a.wake:
				timer.Stop()
			}
			continue
		}
		if a.state.Status == ignored {
			a.event("每日忽略时段结束，重新检测")
			a.state.Status = "重新检测"
		}
		// A stopped container may have missed the entire scheduled window.
		if c.IgnoreEnabled && a.state.Bad > 0 && !c.boundary(time.Unix(a.state.Last, 0)).After(start) {
			a.state.clear()
		}
		a.Unlock()
		ctx := context.Background()
		var cancel context.CancelFunc
		if !boundary.IsZero() {
			ctx, cancel = context.WithDeadline(ctx, boundary)
		}
		rep := scan(ctx, c)
		if cancel != nil {
			cancel()
		}
		a.Lock()
		if v != a.version {
			a.Unlock()
			continue
		}
		current := time.Now()
		if c.active(current) || !boundary.IsZero() && !current.Before(boundary) {
			a.enterIgnore()
			a.Unlock()
			continue
		}
		now := current.Unix()
		if a.report.Ports != nil && fmt.Sprint(a.report.Ports) != fmt.Sprint(rep.Ports) {
			a.event("网络接口或路由发生变化")
		}
		a.report = rep
		prev := a.state
		if now < a.grace && a.state.Bad == 0 && rep.Verdict == "bad" {
			a.state.Status = "启动保护"
			a.state.Last = now
		} else if a.state.step(c, rep.Verdict, now) {
			a.save("state", a.state)
			a.event("最终复查仍异常，准备请求关机")
			result := power(true, c.Schedule)
			if result == ignored || c.active(time.Now()) {
				a.enterIgnore()
				a.Unlock()
				continue
			}
			if result != "已提交关机请求" {
				a.state.Done = false
				a.state.Deadline = now + 30
				a.state.Status = "关机失败，稍后重试"
				a.event("关机失败 " + result)
			} else {
				a.state.Status = result
			}
		}
		if prev.Status != a.state.Status {
			a.event(a.state.Status)
		}
		a.save("state", a.state)
		wait := a.state.wait(c)
		if a.state.Status == "启动保护" {
			wait = time.Duration(c.Fast) * time.Second
		}
		if a.state.Pause > now {
			wait = min(wait, time.Duration(a.state.Pause-now)*time.Second)
		}
		pending := a.state.Bad > 0
		if !boundary.IsZero() {
			wait = min(wait, time.Until(boundary))
		}
		a.Unlock()
		timer := time.NewTimer(wait)
	waiting:
		for {
			select {
			case <-timer.C:
				break waiting
			case <-a.wake:
				a.Lock()
				changed := a.version != v
				a.Unlock()
				if changed || !pending {
					timer.Stop()
					time.Sleep(time.Second)
					break waiting
				}
			}
		}
	}
}
func (a *App) api(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(code int, s string) { http.Error(w, s, code) }
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
		fail(400, "请求格式错误")
		return
	}
	var in struct {
		Password string
		Config   Config
		Minutes  int
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in) != nil {
		fail(400, "无效数据")
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/api/")
	send := func(x any) { json.NewEncoder(w).Encode(x) }
	a.Lock()
	defer a.Unlock()
	if op == "login" {
		if time.Now().Before(a.next) {
			fail(429, "请稍后再试")
			return
		}
		var hash []byte
		a.read("password", &hash)
		if bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil {
			a.next = time.Now().Add(2 * time.Second)
			fail(401, "密码不正确")
			return
		}
		a.session = token()
		a.expires = time.Now().Add(12 * time.Hour)
		send(a.session)
		return
	}
	if a.session == "" || r.Header.Get("Authorization") != "Bearer "+a.session || time.Now().After(a.expires) {
		fail(401, "请登录")
		return
	}
	switch op {
	case "logout":
		a.session = ""
	case "password":
		if len(in.Password) < 12 || len(in.Password) > 72 {
			fail(400, "密码长度需为 12 至 72 字节")
			return
		}
		hash, e := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
		if e != nil {
			fail(400, "密码错误")
			return
		}
		a.save("password", hash)
		a.session = ""
	case "state":
		now := time.Now()
		send(map[string]any{
			"ignoring": a.config.active(now), "clock": now.Format("15:04:05 MST -07:00"), "zone": now.Location().String(),
			"config": a.config, "state": a.state, "report": a.report, "events": a.events, "now": time.Now().Unix(),
			"build": map[string]string{"version": version, "revision": revision, "built": built, "platform": runtime.GOOS + "/" + runtime.GOARCH},
		})
		return
	case "power":
		a.Unlock()
		answer := power(false, Schedule{})
		a.Lock()
		send(answer)
		return
	case "save":
		c := in.Config
		if !c.IgnoreEnabled && (c.IgnoreStart == "" || c.IgnoreEnd == "") {
			c.Schedule = suggestedSchedule
		}
		if c.GatewayMethod == "" {
			c.GatewayMethod = "auto"
		}
		if err := c.validate(); err != nil {
			fail(400, err.Error())
			return
		}
		if c.Auto && !c.Dry {
			if power(false, Schedule{}) != "yes" {
				fail(400, "未获得关机授权，保留原配置")
				return
			}
		}
		if c.Webhook != a.config.Webhook {
			a.db.Exec("DELETE FROM queue")
		}
		previous := a.config
		previous.Schedule = c.Schedule
		a.config = c
		a.save("config", c)
		if previous != c {
			a.state.clear()
			a.state.Armed = false
			a.state.Status = "等待首次联网"
		}
		if c.active(time.Now()) {
			a.enterIgnore()
		}
		a.event("检测配置已保存")
	case "pause":
		if in.Minutes < 0 || in.Minutes > 1440 {
			fail(400, "维护时间无效")
			return
		}
		a.state.Pause = time.Now().Unix() + int64(in.Minutes)*60
		a.state.clear()
		a.event(fmt.Sprintf("维护暂停 %d 分钟", in.Minutes))
	case "scan":
		if a.config.active(time.Now()) {
			fail(409, "每日忽略时段内暂停检测")
			return
		}
		a.signal()
		send(true)
		return
	case "simulate":
		c := a.config
		c.Dry = true
		s := State{Armed: true}
		var rows []string
		var t int64
		for i := 0; i < c.Failures; i++ {
			t = int64(i * c.Fast)
			s.step(c, "bad", t)
			rows = append(rows, fmt.Sprintf("+%ds  %s", t, s.Status))
		}
		t += int64(c.Delay)
		s.step(c, "bad", t)
		rows = append(rows, fmt.Sprintf("+%ds  %s", t, s.Status))
		send(rows)
		return
	default:
		fail(404, "未知操作")
		return
	}
	a.save("state", a.state)
	a.version++
	a.signal()
	send(true)
}
func main() {
	db, e := sql.Open("sqlite", "/data/guard.db")
	if e != nil {
		log.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("CREATE TABLE IF NOT EXISTS kv(key TEXT PRIMARY KEY,value BLOB);CREATE TABLE IF NOT EXISTS queue(id INTEGER PRIMARY KEY AUTOINCREMENT,body TEXT)"); e != nil {
		log.Fatal(e)
	}
	a := &App{db: db, config: defaults, wake: make(chan struct{}, 1)}
	a.read("config", &a.config)
	a.read("events", &a.events)
	var hash []byte
	if !a.read("password", &hash) {
		pass := token()
		hash, e = bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
		if e != nil {
			log.Fatal(e)
		}
		a.save("password", hash)
		log.Print("首次登录密码（登录后请修改） ", pass)
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil {
		log.Fatal(e)
	}
	if !a.read("state", &a.state) || a.state.Boot != string(boot) {
		a.state = State{Boot: string(boot)}
	}
	a.grace = time.Now().Unix() + int64(a.config.Grace)
	a.event("服务启动")
	go a.notifications()
	go a.loop()
	go monitorLinks(func() {
		a.Lock()
		defer a.Unlock()
		if a.config.Watch && !a.config.active(time.Now()) {
			a.signal()
		}
	})
	http.HandleFunc("/api/", a.api)
	http.Handle("/", http.FileServer(http.Dir("/web")))
	port := os.Getenv("WEB_PORT")
	if port == "" {
		port = "9527"
	}
	server := http.Server{Addr: ":" + port, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(server.ListenAndServe())
}
