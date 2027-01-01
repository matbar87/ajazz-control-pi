package mdns

import (
	"net"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// Panel odpowiada na nową i na dawną nazwę, a na obce nie.
func TestHostNames(t *testing.T) {
	listen := func() net.PacketConn {
		c, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}
	lo0 := &Server{port: 80, conn: ipv4.NewPacketConn(listen())} // pytanie przed ustaleniem adresu nie może nic zepsuć
	lo0.answer(&dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("klikaros.local.")}}}, lo.Index, listen().LocalAddr())
	s, me := &Server{host: []string{"klikaros.local.", "ajazz.local."}, port: 80, conn: ipv4.NewPacketConn(listen())}, listen()
	for name, want := range map[string]bool{"klikaros.local.": true, "Ajazz.local.": true, "drukarka.local.": false} {
		q := dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
		s.answer(&dnsmessage.Message{Header: dnsmessage.Header{ID: 7}, Questions: []dnsmessage.Question{q}}, lo.Index, me.LocalAddr())
		b := make([]byte, 1500)
		me.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, _, err := me.ReadFrom(b)
		if (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil {
			continue
		}
		var m dnsmessage.Message
		if err := m.Unpack(b[:n]); err != nil || m.ID != 7 || len(m.Answers) != 1 || m.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{127, 0, 0, 1} {
			t.Errorf("%s: %+v %v", name, m, err)
		}
	}
}
