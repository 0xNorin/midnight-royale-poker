package sshserver

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// rttProxy introduces realistic symmetric RTT latency between SSH clients and
// the local Wish server using a pipelined per-direction delay queue so large
// frames aren't artificially serialized chunk-by-chunk, and tracks active
// connections so Close always tears down immediately.
type rttProxy struct {
	ln     net.Listener
	target string
	oneWay time.Duration
	wg     sync.WaitGroup
	mu     sync.Mutex
	conns  map[net.Conn]struct{}
}

func startRTTProxy(tb testing.TB, target string, rtt time.Duration) *rttProxy {
	tb.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	p := &rttProxy{ln: ln, target: target, oneWay: rtt / 2, conns: map[net.Conn]struct{}{}}
	p.wg.Add(1)
	go p.acceptLoop()
	return p
}

func (p *rttProxy) Addr() string { return p.ln.Addr().String() }

func (p *rttProxy) track(c net.Conn) {
	p.mu.Lock()
	p.conns[c] = struct{}{}
	p.mu.Unlock()
}

func (p *rttProxy) untrack(c net.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
	_ = c.Close()
}

func (p *rttProxy) Close() {
	_ = p.ln.Close()
	p.mu.Lock()
	for c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
	p.wg.Wait()
}

func (p *rttProxy) acceptLoop() {
	defer p.wg.Done()
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.track(client)
		p.wg.Add(1)
		go func(c net.Conn) {
			defer p.wg.Done()
			defer p.untrack(c)
			up, err := net.DialTimeout("tcp", p.target, 3*time.Second)
			if err != nil {
				return
			}
			p.track(up)
			defer p.untrack(up)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); p.pipe(up, c); _ = up.Close() }()
			go func() { defer wg.Done(); p.pipe(c, up); _ = c.Close() }()
			wg.Wait()
		}(client)
	}
}

type delayedChunk struct {
	at   time.Time
	data []byte
}

func (p *rttProxy) pipe(dst, src net.Conn) {
	if p.oneWay <= 0 {
		_, _ = io.Copy(dst, src)
		return
	}
	ch := make(chan delayedChunk, 256)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for item := range ch {
			if wait := time.Until(item.at); wait > 0 {
				time.Sleep(wait)
			}
			if _, err := dst.Write(item.data); err != nil {
				return
			}
		}
	}()
	buf := make([]byte, 32768)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			cp := make([]byte, n)
			copy(cp, buf[:n])
			select {
			case ch <- delayedChunk{at: time.Now().Add(p.oneWay), data: cp}:
			case <-done:
				close(ch)
				return
			}
		}
		if err != nil {
			close(ch)
			<-done
			return
		}
	}
}

func readProcessRSSKiB() int64 {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				v, _ := strconv.ParseInt(fields[1], 10, 64)
				return v
			}
		}
	}
	return 0
}

func countOpenFDs() int {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1
	}
	return len(entries)
}

func cpuTimeSec() float64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 + float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
}

func percentile(sorted []time.Duration, pct float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * pct / 100.0)
	return sorted[idx]
}

// TestSSHLoad exercises real concurrent SSH sessions (1, 8, 32+ active players),
// over-capacity rejection, aborted logins, slow readers, abrupt disconnects,
// reconnects, idle traffic, and simulated RTT latency (0, 50, 100, 200 ms).
//
// Gated behind MR_SSH_LOAD=1 (driven by `make ssh-load SESSIONS=32 DURATION=...`).
func TestSSHLoad(t *testing.T) {
	if os.Getenv("MR_SSH_LOAD") == "" {
		t.Skip("run via make ssh-load")
	}
	maxSessions := 32
	if v := os.Getenv("MR_SSH_SESSIONS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxSessions = n
		}
	}
	duration := 15 * time.Second
	if v := os.Getenv("MR_SSH_DURATION"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			duration = d
		}
	}

	shared := mustTestAssets(t)
	// Warm art decoding once so session memory measurements reflect live server steady state.
	_ = shared.Validate()

	srv, err := Start(Config{
		Listen:        "127.0.0.1:0",
		HostKeyPath:   filepath.Join(t.TempDir(), "host_ed25519"),
		MaxSessions:   maxSessions,
		RateEvery:     0,
		ReducedMotion: true,
		Direct:        true,
	}, shared, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	clientKey := testClientKey(t)

	dialAddr := func(addr string) (*gossh.Client, error) {
		return gossh.Dial("tcp", addr, &gossh.ClientConfig{
			User:            "loadplayer",
			Auth:            []gossh.AuthMethod{gossh.PublicKeys(clientKey)},
			HostKeyCallback: gossh.FixedHostKey(srv.HostPublicKey()),
			Timeout:         10 * time.Second,
		})
	}

	// 1. RTT latency sweep (0, 50, 100, 200 ms) measuring key-to-stable-frame latency.
	for _, rtt := range []time.Duration{0, 50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond} {
		addr := srv.Addr()
		var proxy *rttProxy
		if rtt > 0 {
			proxy = startRTTProxy(t, srv.Addr(), rtt)
			addr = proxy.Addr()
		}
		cl, err := dialAddr(addr)
		if err != nil {
			if proxy != nil {
				proxy.Close()
			}
			t.Fatalf("rtt=%v dial: %v", rtt, err)
		}
		sess, err := cl.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		if err := sess.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{}); err != nil {
			t.Fatal(err)
		}
		outPipe, _ := sess.StdoutPipe()
		inPipe, _ := sess.StdinPipe()
		var mu sync.Mutex
		var buf bytes.Buffer
		var lastRead atomic.Int64
		go func() {
			tmp := make([]byte, 16384)
			for {
				n, rerr := outPipe.Read(tmp)
				if n > 0 {
					mu.Lock()
					buf.Write(tmp[:n])
					mu.Unlock()
					lastRead.Store(time.Now().UnixNano())
				}
				if rerr != nil {
					return
				}
			}
		}()
		if err := sess.Shell(); err != nil {
			t.Fatal(err)
		}

		waitMarker := func(needle string) (time.Duration, int) {
			t0 := time.Now()
			mu.Lock()
			startBytes := buf.Len()
			mu.Unlock()
			deadline := time.Now().Add(6 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				cur := buf.Bytes()[startBytes:]
				has := bytes.Contains(cur, []byte(needle))
				n := len(cur)
				mu.Unlock()
				if has && time.Since(time.Unix(0, lastRead.Load())) >= 40*time.Millisecond {
					return time.Since(t0) - 40*time.Millisecond, n
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("rtt=%v timed out waiting for %q", rtt, needle)
			return 0, 0
		}

		waitMarker("E N T E R   T H E   N I G H T")
		var latencies []time.Duration
		var stepBytes []int
		steps := []struct {
			input  string
			needle string
		}{
			{"\r", "C H E C K   I N"},
			{"\x1b[C\x1b[D\r", "Enter: Open"},
			{"\x1b[C", "Azure Palms"},
			{"\r", "Choose your opponent"},
			{"\x1b[C", "02"},
			{"\r", "Start game"},
			{"\r", "Hide cards"},
			{" ", "Show cards"},
			{"\x1b[B", "Show cards"},
			{"p", "Resume"},
			{"\x1b", "Show cards"},
		}
		for _, st := range steps {
			t0 := time.Now()
			mu.Lock()
			startLen := buf.Len()
			mu.Unlock()
			_, _ = inPipe.Write([]byte(st.input))
			deadline := time.Now().Add(6 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				cur := buf.Bytes()[startLen:]
				has := bytes.Contains(cur, []byte(st.needle)) || (st.input == "\x1b[B" && len(cur) > 500) || (st.input == "\x1b" && len(cur) > 500)
				n := len(cur)
				mu.Unlock()
				if has && time.Since(time.Unix(0, lastRead.Load())) >= 40*time.Millisecond {
					lat := max(time.Millisecond, time.Since(t0)-40*time.Millisecond)
					latencies = append(latencies, lat)
					stepBytes = append(stepBytes, n)
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}

		// Measure idle traffic over 2 seconds on the table.
		mu.Lock()
		idleStart := buf.Len()
		mu.Unlock()
		time.Sleep(2 * time.Second)
		mu.Lock()
		idleBytes := buf.Len() - idleStart
		mu.Unlock()

		_, _ = inPipe.Write([]byte("q"))
		time.Sleep(100 * time.Millisecond)
		_, _ = inPipe.Write([]byte("\r"))
		_ = sess.Close()
		_ = cl.Close()
		if proxy != nil {
			proxy.Close()
		}

		slices.Sort(latencies)
		avgBytes := 0
		for _, b := range stepBytes {
			avgBytes += b
		}
		if len(stepBytes) > 0 {
			avgBytes /= len(stepBytes)
		}
		t.Logf("RTT=%4v | steps=%d | p50=%v p95=%v p99=%v | avg_bytes/step=%d | idle_bytes_2s=%d",
			rtt, len(latencies), percentile(latencies, 50), percentile(latencies, 95), percentile(latencies, 99), avgBytes, idleBytes)
	}

	// 2. Concurrency tiers: 1, 8, and maxSessions (default 32) active players +
	// over-capacity probe + aborted login + slow reader + abrupt disconnect + reconnect.
	tiers := []int{1}
	if maxSessions >= 8 {
		tiers = append(tiers, 8)
	}
	if maxSessions > 8 {
		tiers = append(tiers, maxSessions)
	}

	for _, tier := range tiers {
		runtime.GC()
		var memBefore runtime.MemStats
		runtime.ReadMemStats(&memBefore)
		rssBefore := readProcessRSSKiB()
		fdBefore := countOpenFDs()
		gorBefore := runtime.NumGoroutine()
		cpuBefore := cpuTimeSec()
		tierStart := time.Now()

		// Run longer on the full target tier; shorter warmup on 1 & 8 tiers.
		tierDur := 4 * time.Second
		if tier == maxSessions {
			tierDur = duration
		}

		var totalBytes atomic.Int64
		var totalOps atomic.Int64
		var latMu sync.Mutex
		var allLat []time.Duration
		var activeWG sync.WaitGroup
		stopAt := time.Now().Add(tierDur)

		// Launch tier concurrent active players.
		for id := range tier {
			activeWG.Add(1)
			go func(playerID int) {
				defer activeWG.Done()
				cl, err := dialAddr(srv.Addr())
				if err != nil {
					t.Errorf("tier=%d player=%d dial: %v", tier, playerID, err)
					return
				}
				defer cl.Close()
				sess, err := cl.NewSession()
				if err != nil {
					t.Errorf("tier=%d player=%d session: %v", tier, playerID, err)
					return
				}
				defer sess.Close()
				if err := sess.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{}); err != nil {
					t.Errorf("tier=%d player=%d pty: %v", tier, playerID, err)
					return
				}
				outPipe, _ := sess.StdoutPipe()
				inPipe, _ := sess.StdinPipe()

				var lastByte atomic.Int64
				var readBytes atomic.Int64
				slowReader := (tier >= 8 && playerID == tier-1)
				go func() {
					tmp := make([]byte, 8192)
					for {
						if slowReader {
							time.Sleep(150 * time.Millisecond)
						}
						n, rerr := outPipe.Read(tmp)
						if n > 0 {
							readBytes.Add(int64(n))
							totalBytes.Add(int64(n))
							lastByte.Store(time.Now().UnixNano())
						}
						if rerr != nil {
							return
						}
					}
				}()

				if err := sess.Shell(); err != nil {
					t.Errorf("tier=%d player=%d shell: %v", tier, playerID, err)
					return
				}

				// Enter the game (opening -> 18+ -> collection -> select -> intro -> game).
				for _, seq := range []string{"\r", "\x1b[C\x1b[D\r", "\r", "\r", "\r", "\r"} {
					_, _ = inPipe.Write([]byte(seq))
					time.Sleep(120 * time.Millisecond)
				}

				// Active gameplay & scrolling loop until tierDur elapses.
				keys := []string{" ", "\x1b[B", "\x1b[B", "\x1b[A", "\x1b[A", " ", "p", "\x1b"}
				step := 0
				for time.Now().Before(stopAt) {
					// Simulate one abrupt disconnect + immediate reconnect mid-run on player 0.
					if tier >= 8 && playerID == 0 && step == 6 {
						_ = sess.Close()
						_ = cl.Close()
						cl2, err := dialAddr(srv.Addr())
						if err != nil {
							t.Errorf("reconnect failed: %v", err)
							return
						}
						defer cl2.Close()
						s2, err := cl2.NewSession()
						if err != nil {
							return
						}
						defer s2.Close()
						_ = s2.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{})
						o2, _ := s2.StdoutPipe()
						inPipe, _ = s2.StdinPipe()
						go io.Copy(io.Discard, o2)
						_ = s2.Shell()
						step++
						time.Sleep(200 * time.Millisecond)
						continue
					}
					t0 := time.Now()
					before := readBytes.Load()
					_, werr := inPipe.Write([]byte(keys[step%len(keys)]))
					if werr != nil {
						return
					}
					dl := time.Now().Add(2 * time.Second)
					for time.Now().Before(dl) {
						if readBytes.Load() > before {
							lat := time.Since(t0)
							latMu.Lock()
							allLat = append(allLat, lat)
							latMu.Unlock()
							totalOps.Add(1)
							break
						}
						time.Sleep(5 * time.Millisecond)
					}
					step++
					time.Sleep(250 * time.Millisecond)
				}
			}(id)
		}

		// While at peak tier, exercise aborted TCP login AND over-capacity rejection!
		time.Sleep(1200 * time.Millisecond)
		if rawConn, err := net.DialTimeout("tcp", srv.Addr(), 2*time.Second); err == nil {
			_, _ = rawConn.Write([]byte("SSH-2.0-aborted"))
			_ = rawConn.Close()
		}
		if tier == maxSessions {
			if clOver, err := dialAddr(srv.Addr()); err == nil {
				if sOver, err := clOver.NewSession(); err == nil {
					_ = sOver.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{})
					_ = sOver.Shell()
					_ = sOver.Wait()
					_ = sOver.Close()
				}
				_ = clOver.Close()
			}
		}

		// Sample peak metrics while sessions are live.
		var memPeak runtime.MemStats
		runtime.ReadMemStats(&memPeak)
		rssPeak := readProcessRSSKiB()
		fdPeak := countOpenFDs()
		gorPeak := runtime.NumGoroutine()

		activeWG.Wait()

		// Allow clean session teardown and measure recovery.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && srv.Stats().ActiveSessions > 0 {
			time.Sleep(25 * time.Millisecond)
		}
		runtime.GC()
		time.Sleep(150 * time.Millisecond)
		var memAfter runtime.MemStats
		runtime.ReadMemStats(&memAfter)
		rssAfter := readProcessRSSKiB()
		fdAfter := countOpenFDs()
		gorAfter := runtime.NumGoroutine()
		cpuUsed := cpuTimeSec() - cpuBefore
		wall := time.Since(tierStart).Seconds()

		slices.Sort(allLat)
		st := srv.Stats()
		t.Logf("TIER=%2d dur=%.1fs ops=%d bytes=%d | RSS(MiB) before=%.1f peak=%.1f after=%.1f | Heap(MiB) peak=%.1f after=%.1f | CPU=%.2fs (%.1f%%) | goroutines %d->%d->%d | FDs %d->%d->%d | lat p50=%v p95=%v p99=%v | stats=%+v",
			tier, wall, totalOps.Load(), totalBytes.Load(),
			float64(rssBefore)/1024, float64(rssPeak)/1024, float64(rssAfter)/1024,
			float64(memPeak.HeapAlloc)/(1<<20), float64(memAfter.HeapAlloc)/(1<<20),
			cpuUsed, (cpuUsed/max(0.01, wall))*100,
			gorBefore, gorPeak, gorAfter,
			fdBefore, fdPeak, fdAfter,
			percentile(allLat, 50), percentile(allLat, 95), percentile(allLat, 99),
			st,
		)

		if st.ActiveSessions != 0 {
			t.Fatalf("tier=%d left %d active sessions after disconnect", tier, st.ActiveSessions)
		}
		if tier == maxSessions && st.RejectedCapacity < 1 {
			t.Fatalf("tier=%d over-capacity probe was not rejected (stats=%+v)", tier, st)
		}
		if fdBefore > 0 && fdAfter > fdBefore+16 {
			t.Fatalf("tier=%d possible FD leak: before=%d after=%d", tier, fdBefore, fdAfter)
		}
		_ = fmt.Sprint()
	}
}
