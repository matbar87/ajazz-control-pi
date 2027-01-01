package modules

import (
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"errors"

	"github.com/matbar87/klikaros/internal/lang"
)

// ccmOpen odszyfrowuje AES-CCM (RFC 3610), którego nie ma w bibliotece Go.
// Dane kończą się podpisem o długości tag bajtów.
func ccmOpen(b cipher.Block, nonce, data, aad []byte, tag int) ([]byte, error) {
	bad := errors.New(lang.T("nie udało się odszyfrować danych, klucz jest zły"))
	q := 15 - len(nonce) // długość pola z rozmiarem
	if q < 2 || q > 8 || tag < 4 || tag > 16 || tag%2 != 0 || len(data) < tag || len(data) > 1<<16-1 || len(aad) >= 0xFF00 {
		return nil, bad
	}
	n := len(data) - tag
	ctr := make([]byte, 16)
	ctr[0] = byte(q - 1)
	copy(ctr[1:], nonce)
	s0 := make([]byte, 16)
	b.Encrypt(s0, ctr)
	ctr[15] = 1
	out := make([]byte, n)
	cipher.NewCTR(b, ctr).XORKeyStream(out, data[:n])

	x := make([]byte, 16)
	x[0] = byte((tag-2)/2<<3 | q - 1)
	if len(aad) > 0 {
		x[0] |= 0x40
	}
	copy(x[1:], nonce)
	binary.BigEndian.PutUint16(x[14:], uint16(n))
	b.Encrypt(x, x)
	mac := func(p []byte) {
		for len(p) > 0 {
			k := min(16, len(p))
			subtle.XORBytes(x, x[:k], p[:k])
			b.Encrypt(x, x)
			p = p[k:]
		}
	}
	if len(aad) > 0 {
		mac(append(binary.BigEndian.AppendUint16(nil, uint16(len(aad))), aad...))
	}
	mac(out)
	want := make([]byte, tag)
	subtle.XORBytes(want, x[:tag], s0[:tag])
	if subtle.ConstantTimeCompare(want, data[n:]) != 1 {
		return nil, bad
	}
	return out, nil
}
