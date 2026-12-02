package timesync

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/beevik/ntp"
)

const (
	defaultNTPHost     = "pool.ntp.org"
	defaultNTPInterval = 30
	minNTPInterval     = 5
)

// fallbackNTPHosts tried by background SyncNTP after the configured host fails.
// Prefer numeric IPs so Clash/Meta fake-ip cannot hijack DNS for these probes.
var fallbackNTPHosts = []string{
	"ntp.aliyun.com",
	"time.windows.com",
	"216.239.35.0", // time.google.com
	"162.159.200.1", // time.cloudflare.com
}

type Sync struct {
	mu          sync.RWMutex
	offset      time.Duration // local + offset ≈ NTP/true UTC（毫秒级）
	rttMs       int64         // 最近一次 RPC RTT
	updated     time.Time
	lastErr     string
	lastHost    string // host that produced the last successful sync
	ntpHost     string
	intervalSec int
	kick        chan struct{}
	lastLogAt   time.Time
}

func New() *Sync {
	return &Sync{
		ntpHost:     defaultNTPHost,
		intervalSec: defaultNTPInterval,
		kick:        make(chan struct{}, 1),
	}
}

// SetRTT records latest RPC latency; does not change clock offset.
func (s *Sync) SetRTT(rttMs int64) {
	s.mu.Lock()
	s.rttMs = rttMs
	s.mu.Unlock()
}

// Update is kept for callers that still pass chain header time.
// Clock offset is NTP-based; chainUnix is ignored. rttMs updates RTT only.
func (s *Sync) Update(_ int64, rttMs int64) {
	s.SetRTT(rttMs)
}

// ConfigureNTP updates host/interval and triggers an immediate sync.
func (s *Sync) ConfigureNTP(host string, intervalSec int) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = defaultNTPHost
	}
	if intervalSec < minNTPInterval {
		intervalSec = minNTPInterval
	}
	s.mu.Lock()
	s.ntpHost = host
	s.intervalSec = intervalSec
	s.mu.Unlock()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Sync) ntpConfig() (host string, intervalSec int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	host = s.ntpHost
	if host == "" {
		host = defaultNTPHost
	}
	intervalSec = s.intervalSec
	if intervalSec < minNTPInterval {
		intervalSec = defaultNTPInterval
	}
	return host, intervalSec
}

func queryHost(host string) (offset time.Duration, rtt time.Duration, err error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return 0, 0, fmt.Errorf("empty ntp host")
	}
	resp, err := ntp.Query(host)
	if err != nil {
		return 0, 0, err
	}
	if err := resp.Validate(); err != nil {
		return 0, 0, err
	}
	return resp.ClockOffset, resp.RTT, nil
}

func (s *Sync) applySuccess(host string, offset time.Duration) {
	s.mu.Lock()
	s.offset = offset
	s.updated = time.Now()
	s.lastErr = ""
	s.lastHost = host
	s.mu.Unlock()
}

func (s *Sync) applyFailure(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.lastErr = err.Error()
	s.mu.Unlock()
}

func (s *Sync) logFail(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.lastLogAt.IsZero() && time.Since(s.lastLogAt) < 60*time.Second {
		return
	}
	s.lastLogAt = time.Now()
	log.Printf("ntp sync: %v", err)
}

// ProbeNTP queries a specific host only (no fallback). On success updates offset.
func (s *Sync) ProbeNTP(host string) (offsetMs, rttMs int64, usedHost string, err error) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = defaultNTPHost
	}
	offset, rtt, err := queryHost(host)
	if err != nil {
		s.applyFailure(err)
		return 0, 0, host, err
	}
	s.applySuccess(host, offset)
	return offset.Milliseconds(), rtt.Milliseconds(), host, nil
}

// SyncNTP queries the configured NTP host, then fallback hosts on failure.
func (s *Sync) SyncNTP() error {
	primary, _ := s.ntpConfig()
	hosts := make([]string, 0, 1+len(fallbackNTPHosts))
	hosts = append(hosts, primary)
	seen := map[string]bool{strings.ToLower(primary): true}
	for _, h := range fallbackNTPHosts {
		key := strings.ToLower(h)
		if seen[key] {
			continue
		}
		seen[key] = true
		hosts = append(hosts, h)
	}

	var lastErr error
	for _, host := range hosts {
		offset, _, err := queryHost(host)
		if err != nil {
			lastErr = fmt.Errorf("%s: %w", host, err)
			continue
		}
		s.applySuccess(host, offset)
		if host != primary {
			log.Printf("ntp sync: primary %s failed; using fallback %s", primary, host)
		}
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("ntp sync failed")
	}
	s.applyFailure(lastErr)
	return lastErr
}

// StartNTP refreshes offset on a configurable interval (default 30s, min 5s).
func (s *Sync) StartNTP(ctx context.Context) {
	go func() {
		if err := s.SyncNTP(); err != nil {
			s.logFail(err)
		}
		for {
			_, intervalSec := s.ntpConfig()
			timer := time.NewTimer(time.Duration(intervalSec) * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-s.kick:
				timer.Stop()
				if err := s.SyncNTP(); err != nil {
					s.logFail(err)
				}
			case <-timer.C:
				if err := s.SyncNTP(); err != nil {
					s.logFail(err)
				}
			}
		}
	}()
}

func (s *Sync) OffsetMs() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.offset.Milliseconds()
}

func (s *Sync) RTTMs() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rttMs
}

func (s *Sync) NowChain() time.Time {
	s.mu.RLock()
	off := s.offset
	s.mu.RUnlock()
	return time.Now().Add(off)
}

func (s *Sync) Snapshot() (offsetMs, rttMs int64, updated time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.offset.Milliseconds(), s.rttMs, s.updated
}

// NTPStatus reports whether a successful NTP sync has occurred and last error.
func (s *Sync) NTPStatus() (ok bool, updated time.Time, lastErr, lastHost string, offsetMs int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ok = !s.updated.IsZero()
	return ok, s.updated, s.lastErr, s.lastHost, s.offset.Milliseconds()
}

// NextHourCST returns next top-of-hour in Asia/Shanghai.
func NextHourCST(now time.Time) time.Time {
	loc := cst()
	t := now.In(loc)
	next := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc).Add(time.Hour)
	return next
}

// Next1159CST returns next 11:59:00 Asia/Shanghai (+ optional delay).
func Next1159CST(now time.Time, delayMs int) time.Time {
	loc := cst()
	t := now.In(loc)
	target := time.Date(t.Year(), t.Month(), t.Day(), 11, 59, 0, 0, loc)
	if delayMs > 0 {
		target = target.Add(time.Duration(delayMs) * time.Millisecond)
	}
	if !t.Before(target) {
		target = target.Add(24 * time.Hour)
	}
	return target
}

func cst() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}

// CST returns Asia/Shanghai (or fixed +08).
func CST() *time.Location { return cst() }
