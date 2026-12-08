// Package demo writes the logs behind `logweave serve -demo`: five files
// from an invented shop, each in a different format, with two hours of
// history that include a database incident, and new lines as time goes on.
//
// The incident, forty minutes before the demo starts: the database
// connection pool runs dry. The API logs query timeouts, nginx answers
// 504, the billing service throws, the worker retries with backoff, and
// syslog records the pool's restart.
package demo

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Files are the logs the demo writes, by source name.
var Files = []string{"api.jsonl", "access.log", "worker.log", "billing.log", "system.log"}

// Shop writes the demo's logs.
type Shop struct {
	dir   string
	rng   *rand.Rand
	files map[string]*os.File
	seq   int
	// incident is when the pool runs dry, and for how long.
	incident time.Time
	length   time.Duration
}

// New opens the demo's files in dir.
func New(dir string, now time.Time, seed uint64) (*Shop, error) {
	s := &Shop{
		dir: dir, files: map[string]*os.File{},
		rng:      rand.New(rand.NewPCG(seed, seed^0x5eed)), //nolint:gosec // invented logs
		incident: now.Add(-40 * time.Minute), length: 9 * time.Minute,
	}
	for _, name := range Files {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // the demo's own folder
		if err != nil {
			s.Close()
			return nil, err
		}
		s.files[name] = f
	}
	return s, nil
}

// Close closes the files.
func (s *Shop) Close() {
	for _, f := range s.files {
		_ = f.Close()
	}
}

func (s *Shop) write(file, line string) {
	_, _ = s.files[file].WriteString(line + "\n")
}

// trouble is how deep into the incident t is: 0 outside, rising to 1.
func (s *Shop) trouble(t time.Time) float64 {
	d := t.Sub(s.incident)
	if d < 0 || d > s.length {
		return 0
	}
	x := float64(d) / float64(s.length)
	return math.Sin(x * math.Pi)
}

// History writes the two hours before now.
func (s *Shop) History(now time.Time) {
	start := now.Add(-2 * time.Hour)
	nextSys := start
	for t := start; t.Before(now); {
		s.request(t)
		if !t.Before(nextSys) {
			s.system(t)
			nextSys = t.Add(time.Duration(20+s.rng.IntN(60)) * time.Second)
		}
		// About two requests a second, more in the evening rush the
		// incident falls in.
		gap := time.Duration(s.rng.ExpFloat64() * float64(450*time.Millisecond))
		t = t.Add(max(gap, 5*time.Millisecond))
	}
	s.pool(s.incident, "exhausted")
	s.pool(s.incident.Add(s.length), "restarted")
}

// Live keeps writing new lines until ctx is done.
func (s *Shop) Live(ctx context.Context) {
	tick := time.NewTimer(0)
	defer tick.Stop()
	nextSys := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		s.request(now)
		if now.After(nextSys) {
			s.system(now)
			nextSys = now.Add(time.Duration(20+s.rng.IntN(40)) * time.Second)
		}
		tick.Reset(time.Duration(150+s.rng.IntN(700)) * time.Millisecond)
	}
}

var (
	paths   = []string{"/api/products", "/api/products/{id}", "/api/cart", "/api/checkout", "/api/search", "/healthz"}
	weights = []int{30, 35, 12, 6, 15, 2}
	users   = []string{"u-1042", "u-2208", "u-3391", "u-4410", "u-5127", "u-6083", "u-7754", "-"}
	agents  = []string{"Mozilla/5.0 (X11; Linux x86_64) Firefox/133.0", "Mozilla/5.0 (Macintosh) Safari/605.1", "shop-ios/4.2", "kube-probe/1.31"}
	jobs    = []string{"send-receipt", "resize-image", "sync-stock", "recalc-cart"}
)

func (s *Shop) pick() string {
	n := s.rng.IntN(100)
	for i, w := range weights {
		if n < w {
			return paths[i]
		}
		n -= w
	}
	return paths[0]
}

func (s *Shop) trace() string { return fmt.Sprintf("%016x", s.rng.Uint64()) }

// request writes one request through the shop: the API's JSON line,
// nginx's access line, and sometimes billing and worker lines.
func (s *Shop) request(t time.Time) {
	s.seq++
	bad := s.trouble(t)
	path := s.pick()
	shown := strings.Replace(path, "{id}", fmt.Sprint(100+s.rng.IntN(900)), 1)
	method := "GET"
	if path == "/api/cart" || path == "/api/checkout" {
		method = "POST"
	}
	ms := 4 + s.rng.ExpFloat64()*18
	if path == "/api/search" {
		ms *= 3
	}
	usesDB := path != "/healthz"
	status := 200
	if method == "POST" {
		status = 201
	}
	level, msg := "INFO", "request served"
	trace := s.trace()
	user := users[s.rng.IntN(len(users))]
	switch {
	case usesDB && bad > 0 && s.rng.Float64() < bad*0.7:
		ms = 2000 + s.rng.Float64()*3000
		status, level, msg = 504, "ERROR", "query timed out waiting for a connection"
	case usesDB && bad > 0:
		ms *= 1 + bad*30
		if ms > 500 {
			level, msg = "WARN", "slow request"
		}
	case s.rng.Float64() < 0.004:
		status, level, msg = 500, "ERROR", "unexpected error"
	case path == "/api/products/{id}" && s.rng.Float64() < 0.03:
		status, msg = 404, "product not found"
	case s.rng.Float64() < 0.01:
		level, msg = "WARN", "slow request"
		ms += 600
	}
	api := fmt.Sprintf(`{"time":%q,"level":%q,"msg":%q,"method":%q,"path":%q,"status":%d,"dur_ms":%.1f,"trace_id":%q,"user":%q,"service":"api"}`,
		t.UTC().Format("2006-01-02T15:04:05.000Z07:00"), level, msg, method, shown, status, ms, trace, user)
	if status == 504 {
		api = strings.TrimSuffix(api, "}") + `,"error":"pq: canceling statement due to user request","pool_in_use":50,"pool_max":50}`
	}
	s.write("api.jsonl", api)

	end := t.Add(time.Duration(ms * float64(time.Millisecond)))
	ip := fmt.Sprintf("203.0.113.%d", 10+s.rng.IntN(200))
	bytes := 200 + s.rng.IntN(4000)
	if status >= 500 {
		bytes = 160
	}
	s.write("access.log", fmt.Sprintf(`%s - - [%s] "%s %s HTTP/1.1" %d %d "-" %q %.3f`,
		ip, end.Format("02/Jan/2006:15:04:05 -0700"), method, shown, status, bytes, agents[s.rng.IntN(len(agents))], ms/1000))

	if path == "/api/checkout" {
		s.billing(end, trace, status >= 500)
	}
	if method == "POST" || s.rng.Float64() < 0.08 {
		s.job(end.Add(time.Duration(s.rng.IntN(300))*time.Millisecond), bad)
	}
}

func (s *Shop) billing(t time.Time, trace string, failed bool) {
	stamp := t.Format("2006-01-02 15:04:05,000")
	order := 90000 + s.seq
	if !failed {
		s.write("billing.log", fmt.Sprintf("%s INFO  [pool-2-thread-%d] PaymentService - captured order=%d amount=%.2f trace=%s", stamp, 1+s.rng.IntN(8), order, 5+s.rng.Float64()*200, trace))
		return
	}
	s.write("billing.log", fmt.Sprintf("%s ERROR [pool-2-thread-%d] PaymentService - capture failed order=%d trace=%s", stamp, 1+s.rng.IntN(8), order, trace))
	s.write("billing.log", "org.postgresql.util.PSQLException: Connection to db.internal:5432 refused: pool exhausted (50/50)")
	s.write("billing.log", "\tat org.postgresql.Driver.connect(Driver.java:285)")
	s.write("billing.log", "\tat com.zaxxer.hikari.pool.HikariPool.getConnection(HikariPool.java:181)")
	s.write("billing.log", "\tat shop.billing.PaymentService.capture(PaymentService.java:88)")
	s.write("billing.log", "Caused by: java.net.SocketTimeoutException: connect timed out")
}

func (s *Shop) job(t time.Time, bad float64) {
	job := jobs[s.rng.IntN(len(jobs))]
	id := fmt.Sprintf("j-%06d", s.seq)
	stamp := t.UTC().Format(time.RFC3339Nano)
	took := 20 + s.rng.IntN(400)
	if bad > 0 && s.rng.Float64() < bad*0.8 {
		for attempt := 1; attempt <= 3; attempt++ {
			back := time.Duration(1<<attempt) * time.Second
			s.write("worker.log", fmt.Sprintf(`ts=%s level=warn msg="job failed, will retry" job=%s id=%s attempt=%d backoff=%s err="database is busy"`, stamp, job, id, attempt, back))
			t = t.Add(back)
			stamp = t.UTC().Format(time.RFC3339Nano)
		}
		if s.rng.Float64() < 0.3 {
			s.write("worker.log", fmt.Sprintf(`ts=%s level=error msg="job gave up" job=%s id=%s attempts=3 queue=default`, stamp, job, id))
			return
		}
	}
	s.write("worker.log", fmt.Sprintf(`ts=%s level=info msg="job done" job=%s id=%s took=%dms queue=default`, stamp, job, id, took))
}

var routine = []string{
	"<30>%s shop1 systemd[1]: Started Daily apt download activities.",
	"<78>%s shop1 CRON[%d]: (root) CMD (/usr/local/bin/rotate-receipts)",
	"<38>%s shop1 sshd[%d]: Accepted publickey for deploy from 198.51.100.7 port 51522 ssh2",
	"<29>%s shop1 kernel: [%d.000000] TCP: request_sock_TCP: Possible SYN flooding on port 443. Sending cookies.",
	"<30>%s shop1 systemd[1]: logrotate.service: Succeeded.",
	"<86>%s shop1 sudo[%d]:   deploy : TTY=pts/0 ; PWD=/srv/shop ; USER=root ; COMMAND=/bin/systemctl reload nginx",
}

func (s *Shop) system(t time.Time) {
	i := s.rng.IntN(len(routine))
	if i == 3 && s.rng.Float64() < 0.8 {
		i = 4 // keep the scary one rare
	}
	line := routine[i]
	stamp := t.Format("Jan _2 15:04:05")
	if strings.Count(line, "%") == 2 {
		s.write("system.log", fmt.Sprintf(line, stamp, 1000+s.rng.IntN(30000)))
	} else {
		s.write("system.log", fmt.Sprintf(line, stamp))
	}
}

func (s *Shop) pool(t time.Time, what string) {
	stamp := t.Format("Jan _2 15:04:05")
	switch what {
	case "exhausted":
		s.write("system.log", fmt.Sprintf("<27>%s db1 pgbouncer[812]: pool shop/app: no more connections allowed (max_client_conn 50)", stamp))
	default:
		s.write("system.log", fmt.Sprintf("<29>%s db1 systemd[1]: pgbouncer.service: Main process exited, code=killed, status=9/KILL", stamp))
		s.write("system.log", fmt.Sprintf("<30>%s db1 systemd[1]: Started PgBouncer connection pooler.", stamp))
	}
}
