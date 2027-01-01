package netcfg

import (
	"context"
	"encoding/binary"
	"errors"
	"log"
	"net"
	"syscall"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
)

// SyncTime ustawia zegar z internetu. Raspberry Pi nie ma zegara z baterią,
// a bez dobrej daty nie działają szyfrowane połączenia. Woła done po pierwszym ustawieniu.
func SyncTime(ctx context.Context, done func()) {
	first := true
	for ctx.Err() == nil {
		next := 15 * time.Second
		if first {
			next = 2 * time.Second // sieć może dopiero wstawać
		}
		for _, h := range []string{"pool.ntp.org", "time.cloudflare.com", "time.google.com"} {
			t, err := sntp(ctx, h)
			if err != nil {
				continue
			}
			if d := time.Until(t); d > time.Second || d < -time.Second {
				tv := syscall.NsecToTimeval(t.UnixNano())
				if err := syscall.Settimeofday(&tv); err != nil {
					log.Printf(lang.T("zegar: %v"), err)
				}
			}
			next = 6 * time.Hour
			if first {
				first = false
				done()
			}
			break
		}
		wait(ctx, next)
	}
}

func sntp(ctx context.Context, host string) (time.Time, error) {
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "udp4", net.JoinHostPort(host, "123"))
	if err != nil {
		return time.Time{}, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	req := make([]byte, 48)
	req[0] = 0x23 // wersja 4, klient
	if _, err := c.Write(req); err != nil {
		return time.Time{}, err
	}
	b := make([]byte, 48)
	if n, err := c.Read(b); err != nil || n < 48 {
		return time.Time{}, errors.New(lang.T("zła odpowiedź NTP"))
	}
	if b[0]&7 != 4 || b[1] == 0 || b[1] > 15 {
		return time.Time{}, errors.New(lang.T("serwer NTP nie zna czasu"))
	}
	sec := int64(binary.BigEndian.Uint32(b[40:])) - 2208988800
	frac := int64(binary.BigEndian.Uint32(b[44:])) * 1e9 >> 32
	return time.Unix(sec, frac).Add(time.Since(start) / 2), nil
}
