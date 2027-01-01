// Package mdns wyszukuje usługi w sieci lokalnej i odpowiada na pytania o nazwę <host>.local.
package mdns

import (
	"context"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

var group = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// Service to znaleziona usługa.
type Service struct {
	Name string            `json:"name"` // pełna nazwa, np. „Salon._googlecast._tcp.local.”
	Host string            `json:"host"`
	IP   string            `json:"ip"`
	Port int               `json:"port"`
	TXT  map[string]string `json:"txt"`
}

type Server struct {
	mu     sync.Mutex
	host   []string // „klikaros-salon.local.”, dalej nazwy zastępcze
	port   uint16
	typ    string // usługa, po której znajdują się panele, i jej opis
	inst   string
	txt    []string
	browse map[*browser]bool
	found  map[string]map[string]*Service // typ → nazwa → usługa; zostaje po zatrzymaniu modułu
	conn   *ipv4.PacketConn
	ifaces map[int]net.Interface
	hosts  map[string]string // nazwa → IP
}

type browser struct {
	typ string
	fn  func(Service)
}

// New uruchamia serwer, który ogłasza konfigurator na podanym porcie. Odpowiada na każdą z nazw hosta, a pierwsza jest główna.
func New(ctx context.Context, port int, hosts ...string) *Server {
	s := &Server{port: uint16(port), browse: map[*browser]bool{},
		ifaces: map[int]net.Interface{}, hosts: map[string]string{}, found: map[string]map[string]*Service{}}
	s.SetHosts(hosts...)
	go s.run(ctx)
	return s
}

// SetHosts zmienia nazwy, na które serwer odpowiada.
func (s *Server) SetHosts(hosts ...string) {
	list := make([]string, len(hosts))
	for i, h := range hosts {
		list[i] = strings.ToLower(h) + ".local."
	}
	s.mu.Lock()
	s.host = list
	s.mu.Unlock()
}

// Port to port konfiguratora.
func (s *Server) Port() int { return int(s.port) }

// Announce ogłasza usługę typu „_nazwa._tcp” z opisem i od razu rozsyła ją po sieci.
func (s *Server) Announce(typ, name string, txt ...string) {
	s.mu.Lock()
	s.typ = typ + ".local."
	s.inst, s.txt = name+"."+s.typ, txt
	s.mu.Unlock()
	s.announce()
}

func (s *Server) announce() {
	s.mu.Lock()
	typ, list := s.typ, make([]int, 0, len(s.ifaces))
	for i := range s.ifaces {
		list = append(list, i)
	}
	s.mu.Unlock()
	if typ == "" {
		return
	}
	q := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(typ), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}}}
	for _, i := range list {
		s.answer(&q, i, nil)
	}
}

func (s *Server) run(ctx context.Context) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var e error
		err := c.Control(func(fd uintptr) {
			e = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		})
		if err != nil {
			return err
		}
		return e
	}}
	var pc net.PacketConn
	for {
		var err error
		if pc, err = lc.ListenPacket(ctx, "udp4", "0.0.0.0:5353"); err == nil {
			break
		}
		log.Printf("mdns: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
	conn := ipv4.NewPacketConn(pc)
	_ = conn.SetControlMessage(ipv4.FlagInterface, true)
	_ = conn.SetMulticastLoopback(true)
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	go func() { <-ctx.Done(); pc.Close() }()
	go func() {
		for i := 0; ctx.Err() == nil; i++ {
			fresh := s.join()
			if fresh || i%6 == 0 {
				s.query()
			}
			if fresh {
				s.announce()
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}()
	buf := make([]byte, 9000)
	for {
		n, cm, src, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("mdns: %v", err)
			}
			return
		}
		ifi := 0
		if cm != nil {
			ifi = cm.IfIndex
		}
		var m dnsmessage.Message
		if m.Unpack(buf[:n]) != nil {
			continue
		}
		if m.Response {
			s.learn(&m)
		} else {
			s.answer(&m, ifi, src)
		}
	}
}

// join dołącza do grupy na nowych interfejsach; zwraca true, gdy coś się zmieniło.
func (s *Server) join() bool {
	list, _ := net.Interfaces()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := map[int]net.Interface{}
	changed := false
	for _, ifi := range list {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&(net.FlagMulticast|net.FlagLoopback) == 0 || ipOf(ifi.Index) == nil {
			continue
		}
		now[ifi.Index] = ifi
		if _, ok := s.ifaces[ifi.Index]; !ok {
			changed = true
			_ = s.conn.JoinGroup(&ifi, group)
		}
	}
	s.ifaces = now
	return changed
}

func ipOf(index int) net.IP {
	ifi, err := net.InterfaceByIndex(index)
	if err != nil {
		return nil
	}
	addrs, _ := ifi.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return n.IP.To4()
		}
	}
	return nil
}

func (s *Server) send(b []byte, only int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return
	}
	for i, ifi := range s.ifaces {
		if only != 0 && i != only {
			continue
		}
		if s.conn.SetMulticastInterface(&ifi) == nil {
			_, _ = s.conn.WriteTo(b, nil, group)
		}
	}
}

func (s *Server) query() {
	s.mu.Lock()
	types := map[string]bool{}
	for b := range s.browse {
		types[b.typ] = true
	}
	s.mu.Unlock()
	for t := range types {
		n, err := dnsmessage.NewName(t)
		if err != nil {
			continue
		}
		m := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: n, Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}}}
		if b, err := m.Pack(); err == nil {
			s.send(b, 0)
		}
	}
}

// Browse zgłasza znane już usługi typu „_nazwa._tcp”, a potem każdą nową lub zmienioną.
func (s *Server) Browse(typ string, fn func(Service)) (stop func()) {
	b := &browser{typ: strings.ToLower(strings.TrimSuffix(typ, ".")) + ".local.", fn: fn}
	var known []Service
	s.mu.Lock()
	s.browse[b] = true
	if s.found[b.typ] == nil {
		s.found[b.typ] = map[string]*Service{}
	}
	for _, v := range s.found[b.typ] {
		if v.IP != "" && v.Port != 0 {
			known = append(known, *v)
		}
	}
	s.mu.Unlock()
	go func() {
		for _, v := range known {
			fn(v)
		}
		for _, d := range []time.Duration{0, 1500, 4000} { // pojedyncze pytanie łatwo ginie w Wi-Fi
			time.Sleep(d * time.Millisecond)
			s.query()
		}
	}()
	return func() { s.mu.Lock(); delete(s.browse, b); s.mu.Unlock() }
}

func (s *Server) learn(m *dnsmessage.Message) {
	s.mu.Lock()
	var calls []func()
	all := append(append([]dnsmessage.Resource{}, m.Answers...), m.Additionals...)
	for _, r := range all {
		if a, ok := r.Body.(*dnsmessage.AResource); ok {
			if len(s.hosts) > 500 {
				clear(s.hosts)
			}
			s.hosts[strings.ToLower(r.Header.Name.String())] = net.IP(a.A[:]).String()
		}
	}
	for typ, found := range s.found {
		changed := map[string]bool{}
		get := func(name string) *Service {
			if !strings.HasSuffix(strings.ToLower(name), "."+typ) {
				return nil
			}
			v := found[name]
			if v == nil {
				if len(found) > 200 {
					return nil
				}
				v = &Service{Name: name, TXT: map[string]string{}}
				found[name] = v
			}
			changed[name] = true
			return v
		}
		for _, r := range all {
			name := r.Header.Name.String()
			switch x := r.Body.(type) {
			case *dnsmessage.PTRResource:
				if strings.EqualFold(name, typ) {
					get(x.PTR.String())
				}
			case *dnsmessage.SRVResource:
				if v := get(name); v != nil {
					v.Port, v.Host = int(x.Port), strings.ToLower(x.Target.String())
				}
			case *dnsmessage.TXTResource:
				if v := get(name); v != nil {
					txt := map[string]string{}
					for _, t := range x.TXT {
						k, val, _ := strings.Cut(t, "=")
						txt[k] = val
					}
					v.TXT = txt
				}
			}
		}
		for name, v := range found {
			ip := s.hosts[v.Host]
			if ip != "" && ip != v.IP {
				v.IP = ip
				changed[name] = true
			}
			if changed[name] && v.IP != "" && v.Port != 0 {
				for b := range s.browse {
					if b.typ == typ {
						c, fn := *v, b.fn
						calls = append(calls, func() { fn(c) })
					}
				}
			}
		}
	}
	s.mu.Unlock()
	for _, c := range calls {
		c()
	}
}

func (s *Server) answer(m *dnsmessage.Message, ifi int, src net.Addr) {
	ip := ipOf(ifi)
	if ip == nil {
		return
	}
	s.mu.Lock()
	hosts, own, ownInst, ownTXT := s.host, s.typ, s.inst, s.txt
	s.mu.Unlock()
	if len(hosts) == 0 { // pytanie przyszło, zanim panel ustalił swój adres
		return
	}
	host := dnsmessage.MustNewName(hosts[0])
	const web = "_http._tcp.local."
	var out dnsmessage.Message
	out.Response, out.Authoritative = true, true
	hdr := func(n string, ttl uint32) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(n), Class: dnsmessage.ClassINET, TTL: ttl}
	}
	a := dnsmessage.Resource{Header: hdr(hosts[0], 120), Body: &dnsmessage.AResource{A: [4]byte(ip)}}
	for _, q := range m.Questions {
		name := strings.ToLower(q.Name.String())
		switch {
		case slices.Contains(hosts, name) && (q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeALL):
			r := a
			r.Header = hdr(name, 120)
			out.Answers = append(out.Answers, r)
		case (name == web || own != "" && name == own) && (q.Type == dnsmessage.TypePTR || q.Type == dnsmessage.TypeALL):
			typ, inst, txt := web, "KlikarOS."+web, []string{"path=/"}
			if name == own {
				typ, inst, txt = own, ownInst, ownTXT
			} else if label, _, _ := strings.Cut(hosts[0], "."); label != "klikaros" { // nazwa usługi musi być jedna w sieci
				inst = "KlikarOS " + strings.TrimPrefix(label, "klikaros-") + "." + web
			}
			out.Answers = append(out.Answers, dnsmessage.Resource{Header: hdr(typ, 4500), Body: &dnsmessage.PTRResource{PTR: dnsmessage.MustNewName(inst)}})
			out.Additionals = append(out.Additionals,
				dnsmessage.Resource{Header: hdr(inst, 120), Body: &dnsmessage.SRVResource{Port: s.port, Target: host}},
				dnsmessage.Resource{Header: hdr(inst, 4500), Body: &dnsmessage.TXTResource{TXT: txt}}, a)
		}
	}
	if len(out.Answers) == 0 {
		return
	}
	// Prosty klient (np. getent) pyta z innego portu i czeka na odpowiedź tylko do siebie.
	if u, ok := src.(*net.UDPAddr); ok && u.Port != 5353 {
		out.ID, out.Questions = m.ID, m.Questions
		if b, err := out.Pack(); err == nil {
			s.mu.Lock()
			_, _ = s.conn.WriteTo(b, nil, src)
			s.mu.Unlock()
		}
		return
	}
	if b, err := out.Pack(); err == nil {
		s.send(b, ifi)
	}
}
