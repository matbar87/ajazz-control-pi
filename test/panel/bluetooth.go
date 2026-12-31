package main

import (
	"encoding/hex"
	"log"
	"os"
	"time"
)

// bluetooth udaje układ Bluetooth przez /dev/vhci: odpowiada na polecenia i po włączeniu nasłuchu
// co sekundę podaje jedno ogłoszenie (treść szesnastkowo w argumencie).
func bluetooth(adv string) {
	data, err := hex.DecodeString(adv)
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.OpenFile("/dev/vhci", os.O_RDWR, 0)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := f.Write([]byte{0xFF, 0}); err != nil {
		log.Fatal(err)
	}
	reply := map[uint16][]byte{
		0x1001: {9, 0, 0, 9, 0x0F, 0, 0, 0},          // wersja 5.0
		0x1002: make([]byte, 64),                     // obsługiwane polecenia
		0x1003: {0, 0, 0, 0, 0x60, 0, 0, 0},          // tylko LE
		0x1005: {0, 4, 64, 8, 0, 8, 0},               // bufory
		0x1009: {0x56, 0x34, 0x12, 0xEB, 0x27, 0xB8}, // adres
		0x2002: {27, 0, 8},                           // bufory LE
		0x2003: make([]byte, 8),                      // możliwości LE
		0x201C: {0, 0, 0, 0, 0, 0, 0, 0},             // stany
	}
	on := make(chan bool, 4)
	go func() {
		active := false
		for {
			select {
			case active = <-on:
			case <-time.After(time.Second):
			}
			if active {
				e := append([]byte{4, 0x3E, byte(12 + len(data)), 2, 1, 0, 0, 0x5E, 0x4D, 0x3C, 0x38, 0xC1, 0xA4, byte(len(data))}, data...)
				if _, err := f.Write(append(e, 0xC4)); err != nil { // -60 dBm
					log.Print(err)
				}
			}
		}
	}()
	buf := make([]byte, 2048)
	for {
		n, err := f.Read(buf)
		if err != nil {
			log.Fatal(err)
		}
		if n < 4 || buf[0] != 1 {
			continue
		}
		op := uint16(buf[1]) | uint16(buf[2])<<8
		log.Printf("BT polecenie %04x", op)
		if op == 0x200C {
			on <- buf[4] == 1
		}
		if op == 0x200B {
			log.Printf("BT parametry nasłuchu % x", buf[4:n])
		}
		r := append([]byte{4, 0x0E, 0, 1, buf[1], buf[2], 0}, reply[op]...)
		r[2] = byte(len(r) - 3)
		if _, err := f.Write(r); err != nil {
			log.Print(err)
		}
	}
}
