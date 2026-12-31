# Przypięte wersje wszystkiego, co trafia do obrazu.
UBUNTU=${UBUNTU:-http://archive.ubuntu.com/ubuntu/pool/main}
WPA_URL=$UBUNTU/w/wpa/wpa_2.11.orig.tar.xz
WPA_SHA=9f1109e2aef8e591004bec8e9d8dd363be61c2edaf99f4cc14e35b74316d5a45
BUSYBOX_URL=$UBUNTU/b/busybox/busybox_1.37.0.orig.tar.bz2
BUSYBOX_SHA=3311dff32e746499f4df0d5df04d7eb396382d7e108bb9250e7b519b837043a4
LIBNL_URL=$UBUNTU/libn/libnl3/libnl3_3.7.0.orig.tar.gz
LIBNL_SHA=9fe43ccbeeea72c653bdcf8c93332583135cda46a79507bfd0a483bb57f65939
ZIG_VERSION=0.17.1                                            # pakiet „ziglang” z PyPI
RPI_FIRMWARE_REV=5ae53961ff9a22870b45df22d8461469aedc939f     # github.com/raspberrypi/firmware
WIFI_FIRMWARE_REV=323b1ec66b69c7b8f0f5cfa47e282d085b2e129e    # github.com/RPi-Distro/firmware-nonfree
BT_FIRMWARE_REV=924fde7d1f0613d796e4512ac44ac33e4b91c4e3      # github.com/RPi-Distro/bluez-firmware
KERNEL_VERSION=6.18.71                                        # katalog modules/ w tej wersji raspberrypi/firmware
