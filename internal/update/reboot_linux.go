package update

import (
	"syscall"
	"unsafe"
)

// reboot2 przekazuje jądru dodatkowy tekst, np. „0 tryboot”.
func reboot2(arg *byte) error {
	const restart2 = 0xA1B2C3D4
	_, _, e := syscall.Syscall6(syscall.SYS_REBOOT, syscall.LINUX_REBOOT_MAGIC1, syscall.LINUX_REBOOT_MAGIC2, restart2, uintptr(unsafe.Pointer(arg)), 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
