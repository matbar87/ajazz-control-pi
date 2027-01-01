package netcfg

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// stayAwake wyłącza oszczędzanie energii karty Wi-Fi. W tym trybie karta Zero W przesypia ogłoszenia urządzeń
// w sieci domowej i odpowiada z opóźnieniem, a panel jest zasilany z gniazdka.
func stayAwake(iface string) error {
	const setPower = 0x8B2C // SIOCSIWPOWER
	var q struct {
		name     [16]byte
		value    int32
		fixed    uint8
		disabled uint8
		flags    uint16
		_        [8]byte
	}
	copy(q.name[:15], iface)
	q.disabled = 1
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), setPower, uintptr(unsafe.Pointer(&q))); e != 0 {
		return e
	}
	return nil
}
