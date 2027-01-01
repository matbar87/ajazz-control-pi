package web

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/home"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/netcfg"
	"github.com/matbar87/klikaros/internal/render"
)

const (
	cookieName  = "ajazz"
	sessionTime = 90 * 24 * time.Hour
	codeTime    = 5 * time.Minute
	iterations  = 60000
)

func hashPassword(p string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return fmt.Sprintf("%d$%s$%s", iterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(derive(p, salt, iterations)))
}

func derive(p string, salt []byte, n int) []byte {
	k, err := pbkdf2.Key(sha256.New, p, salt, n, 32)
	if err != nil {
		panic(err)
	}
	return k
}

func checkPassword(hash, p string) bool {
	f := strings.Split(hash, "$")
	if len(f) != 3 {
		return false
	}
	n, _ := strconv.Atoi(f[0])
	salt, err := base64.RawStdEncoding.DecodeString(f[1])
	want, err2 := base64.RawStdEncoding.DecodeString(f[2])
	if err != nil || err2 != nil || n < 1 || n > 1e6 {
		return false
	}
	return subtle.ConstantTimeCompare(want, derive(p, salt, n)) == 1
}

// token to data ważności podpisana skrótem hasła, więc zmiana hasła wylogowuje wszystkich.
func token(hash string, exp int64) string {
	e := strconv.FormatInt(exp, 36)
	h := hmac.New(sha256.New, []byte(hash))
	h.Write([]byte("sesja\n" + e))
	return e + "." + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func validToken(hash, t string) bool {
	e, _, ok := strings.Cut(t, ".")
	exp, err := strconv.ParseInt(e, 36, 64)
	return hash != "" && ok && err == nil && time.Now().Unix() < exp && subtle.ConstantTimeCompare([]byte(token(hash, exp)), []byte(t)) == 1
}

// guard spowalnia zgadywanie kodu i hasła.
type guard struct {
	mu    sync.Mutex
	fails int
	until time.Time
}

func (g *guard) try(f func() bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d := time.Until(g.until); d > 0 {
		return fmt.Errorf(lang.T("za dużo prób, spróbuj za %d s"), int(d.Seconds())+1)
	}
	if f() {
		g.fails = 0
		return nil
	}
	if g.fails++; g.fails >= 5 {
		g.until = time.Now().Add(time.Duration(min(30*(g.fails-4), 600)) * time.Second)
	}
	return errBad
}

var errBad error = lang.Err("kod lub hasło się nie zgadza")

// code to sześć cyfr pokazywanych na klawiszach panelu.
type code struct {
	mu    sync.Mutex
	value string
	end   time.Time
	timer *time.Timer
	quiet time.Duration // przerwa po odrzuceniu kodu przy panelu; rośnie dwukrotnie
	wait  time.Time
}

// showCode pokazuje kod. Prosić o niego może każdy w sieci, dlatego naciśnięcie dowolnego
// klawisza go zdejmuje, a ponowna prośba nie przedłuża wyświetlania.
func (s *Server) showCode() error {
	c := &s.code
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := time.Until(c.wait); d > 0 {
		return fmt.Errorf(lang.T("ktoś zamknął kod przyciskiem na panelu, spróbuj za %d s"), int(d.Seconds())+1)
	}
	if c.value == "" || time.Now().After(c.end) {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		for i := range b {
			b[i] = '0' + b[i]%10
		}
		c.value, c.end = string(b), time.Now().Add(codeTime)
		if c.timer != nil {
			c.timer.Stop()
		}
		c.timer = time.AfterFunc(codeTime, s.hideCode)
	}
	var l core.Looks
	for i := range l {
		l[i] = render.Look{State: "nav", Big: string(c.value[i])}
	}
	s.Takeover("kod", &l)
	s.Console(lang.T("Kod dostępu do konfiguracji: ") + c.value)
	return nil
}

func (s *Server) hideCode() {
	s.code.mu.Lock()
	s.code.value = ""
	s.code.mu.Unlock()
	s.Takeover("kod", nil)
}

// Dismiss zdejmuje kod po naciśnięciu czegoś na panelu.
func (s *Server) Dismiss() {
	c := &s.code
	c.mu.Lock()
	shown := c.value != ""
	if shown {
		c.quiet = min(max(2*c.quiet, 15*time.Second), time.Hour)
		c.wait = time.Now().Add(c.quiet)
	}
	c.mu.Unlock()
	if shown {
		s.hideCode()
	}
}

func (s *Server) checkCode(v string) bool {
	first, blind := s.password() == "", !s.Engine.Visible()
	// Tuż po starcie panel mógł się jeszcze nie zgłosić, a wtedy jawne hasło nie może działać.
	if first && blind && s.CardPass != "" && time.Since(s.started) > 12*time.Second && v == netcfg.DefaultPass {
		return true
	}
	// Ekran na GPIO mógł się zepsuć albo odłączyć i nikt się o tym nie dowie, więc wtedy hasło z karty działa zawsze.
	if s.CardPass != "" && (first || s.Engine.USB() == "") && subtle.ConstantTimeCompare([]byte(v), []byte(s.CardPass)) == 1 {
		return true
	}
	s.code.mu.Lock()
	defer s.code.mu.Unlock()
	return s.code.value != "" && time.Now().Before(s.code.end) && subtle.ConstantTimeCompare([]byte(v), []byte(s.code.value)) == 1
}

// Secret sprawdza kod z ekranu albo hasło, które podano na innym panelu.
func (s *Server) Secret(v string) error {
	h := s.password()
	return s.guard.try(func() bool { return s.checkCode(v) || checkPassword(h, v) })
}

func (s *Server) authed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && validToken(s.password(), c.Value)
}

func (s *Server) password() string { return s.Cfg.Get().Password }

func (s *Server) login(w http.ResponseWriter, hash string) {
	exp := time.Now().Add(sessionTime)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token(hash, exp.Unix()), Path: "/", MaxAge: int(sessionTime.Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func (s *Server) setPassword(p, zone string) (string, error) {
	if len([]rune(p)) < 8 {
		return "", errors.New(lang.T("hasło musi mieć co najmniej 8 znaków"))
	}
	h := hashPassword(p)
	if s.Secured != nil {
		defer s.Secured()
	}
	return h, s.Cfg.Update(func(c *config.Config) error {
		if c.Password == "" {
			c.Home.Born = time.Now().Unix()
		}
		c.Password = h
		if _, err := time.LoadLocation(zone); err == nil && zone != "" {
			c.TimeZone = zone
		}
		return nil
	})
}

// hostOK odrzuca obce nazwy, żeby strona z internetu nie mogła podszyć się pod panel (DNS rebinding).
func (s *Server) hostOK(host string) bool {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	// Wspólny adres może właśnie przechodzić na inny panel, więc działa zawsze.
	if name := strings.TrimSuffix(h, ".local"); h == "localhost" || name == home.Plain || name == home.Old || slices.Contains(s.Home.Hosts(), name) {
		return true
	}
	_, err = netip.ParseAddr(strings.Trim(h, "[]"))
	return err == nil
}
