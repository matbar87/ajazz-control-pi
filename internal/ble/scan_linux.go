package ble

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/matbar87/klikaros/internal/lang"
)

const hciDevUp = 0x400448C9 // HCIDEVUP

// load ładuje sterowniki Bluetooth; na starcie systemu są pomijane, bo rzadko są potrzebne.
func load() {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return
	}
	dir := "/lib/modules/" + unix.ByteSliceToString(u.Release[:])
	list, err := os.ReadFile(dir + "/bluetooth")
	if err != nil {
		return
	}
	for f := range strings.FieldsSeq(string(list)) {
		_ = exec.Command("/bin/insmod", dir+"/"+f).Run() // część jest już załadowana
	}
}

func scan(stop <-chan struct{}, packet func([]byte), eager func() bool) error {
	if _, err := os.Stat("/sys/class/bluetooth/hci0"); err != nil {
		load()
		for i := 0; i < 50; i++ { // układ dostaje najpierw swoje oprogramowanie
			if _, err = os.Stat("/sys/class/bluetooth/hci0"); err == nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err != nil {
			return errors.New(lang.T("nie widzę odbiornika"))
		}
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.BTPROTO_HCI)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	for i := 0; ; i++ {
		if err = unix.IoctlSetInt(fd, hciDevUp, 0); err == nil || err == unix.EALREADY {
			break
		}
		if i == 5 {
			return fmt.Errorf(lang.T("nie udało się włączyć odbiornika: %w"), err)
		}
		time.Sleep(time.Second)
	}
	// Filtr (struct hci_ufilter, 16 bajtów z dopełnieniem; krótszy nowe jądra odrzucają): tylko zdarzenia zakończenia polecenia (0x0E) i LE (0x3E).
	filter := [4]uint32{1 << 4, 1 << 0x0E, 1 << (0x3E - 32), 0}
	if err := unix.SetsockoptString(fd, 0, 2, string(unsafe.Slice((*byte)(unsafe.Pointer(&filter)), 16))); err != nil {
		return fmt.Errorf(lang.T("filtr zdarzeń: %w"), err)
	}
	if err := unix.Bind(fd, &unix.SockaddrHCI{Dev: 0, Channel: unix.HCI_CHANNEL_RAW}); err != nil {
		return err
	}
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 1}); err != nil {
		return err
	}
	enable := func(on byte) error { _, err := unix.Write(fd, []byte{1, 0x0C, 0x20, 2, on, 0}); return err }
	// Nasłuch bierny przez 60 albo 160 ms co 320 ms, bo Wi-Fi korzysta z tej samej anteny.
	begin := func(long bool) error {
		_ = enable(0)
		window := []byte{0x60, 0x00}
		if long {
			window = []byte{0x00, 0x01}
		}
		if _, err := unix.Write(fd, []byte{1, 0x0B, 0x20, 7, 0, 0x00, 0x02, window[0], window[1], 0, 0}); err != nil {
			return err
		}
		return enable(1)
	}
	long := eager()
	if err := begin(long); err != nil {
		return err
	}
	defer enable(0)
	buf := make([]byte, 512)
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		if want := eager(); want != long {
			if long = want; begin(long) != nil {
				return errors.New(lang.T("odbiornik zniknął"))
			}
		}
		n, err := unix.Read(fd, buf)
		switch {
		case err == unix.EAGAIN || err == unix.EINTR:
			if _, err := os.Stat("/sys/class/bluetooth/hci0"); err != nil {
				return errors.New(lang.T("odbiornik zniknął"))
			}
		case err != nil:
			return err
		case n >= 7 && buf[1] == 0x0E:
			if buf[4] == 0x0C && buf[5] == 0x20 && buf[6] != 0 {
				return fmt.Errorf(lang.T("odbiornik odrzucił nasłuch, kod %d"), buf[6])
			}
		default:
			packet(buf[:n])
		}
	}
}
