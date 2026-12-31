#!/bin/bash
# Kompiluje statyczne busybox i wpa_supplicant dla ARMv6 (Pi Zero W; działa też na Zero 2 W).
# Wynik: build/deps/{busybox,wpa_supplicant}
set -euo pipefail
cd "$(dirname "$0")/.."
. os/versions.sh
R=$PWD B=$PWD/build; mkdir -p "$B/dl" "$B/src" "$B/deps" "$B/bin"

fetch() { # URL SHA
  local f=$B/dl/${1##*/}
  [ -f "$f" ] || curl -fsSL --retry 3 -o "$f" "$1"
  echo "$2  $f" | sha256sum -c --quiet
  echo "$f"
}
unpack() { rm -rf "$B/src/$2"; mkdir -p "$B/src/$2"; tar xf "$1" -C "$B/src/$2" --strip-components=1; }

[ -x "$B/venv/bin/python" ] || python3 -m venv "$B/venv"
"$B/venv/bin/python" -m ziglang version 2>/dev/null | grep -qx "$ZIG_VERSION" ||
  "$B/venv/bin/pip" -q install "ziglang==$ZIG_VERSION"
cat >"$B/bin/arm-cc" <<EOF
#!/bin/bash
# Pomija przełączniki konsolidatora, których zig nie zna (używa ich busybox).
a=()
for x in "\$@"; do case \$x in
  -Wl,--warn-common|-Wl,-Map,*|-Wl,--verbose|-Wl,--sort-common|-Wl,--sort-section,*) ;;
  *) a+=("\$x") ;;
esac; done
exec "$B/venv/bin/python" -m ziglang cc -target arm-linux-musleabihf -mcpu=arm1176jzf_s "\${a[@]}"
EOF
for t in ar ranlib; do printf '#!/bin/sh\nexec "%s" -m ziglang %s "$@"\n' "$B/venv/bin/python" $t >"$B/bin/arm-$t"; done
chmod +x "$B"/bin/*
CC=$B/bin/arm-cc AR=$B/bin/arm-ar RANLIB=$B/bin/arm-ranlib
J=$(nproc)

build_busybox() (
  set -e
  unpack "$(fetch $BUSYBOX_URL $BUSYBOX_SHA)" busybox
  cd "$B/src/busybox"
  make -s allnoconfig >/dev/null
  while read -r k; do
    [[ -z $k || $k == \#* ]] && continue
    sed -i "/^# CONFIG_$k is not set/d;/^CONFIG_$k=/d" .config; echo "CONFIG_$k=y" >>.config
  done <"$R/os/busybox.config"
  (yes '' || true) | make -s oldconfig >/dev/null
  # Bez BB_GLOBAL_CONST clang (zig) gubi zapis wskaźnika i część poleceń, np. awk, się wywraca.
  make -s -j"$J" CC="$CC" AR="$AR" HOSTCC=gcc STRIP=true SKIP_STRIP=y \
    CONFIG_EXTRA_CFLAGS="-Oz -w -DBB_GLOBAL_CONST=''" busybox_unstripped >"$B/busybox.log" 2>&1 || {
    tail -30 "$B/busybox.log"; exit 1; }
  cp busybox_unstripped "$B/deps/busybox"
  grep -q "^CONFIG_FLOAT_DURATION=y" .config
)

build_wpa() (
  set -e
  unpack "$(fetch $LIBNL_URL $LIBNL_SHA)" libnl
  unpack "$(fetch $WPA_URL $WPA_SHA)" wpa
  cd "$B/src/libnl"
  ./configure --host=arm-linux-musleabihf --disable-shared --enable-static --disable-cli \
    CC="$CC" AR="$AR" RANLIB="$RANLIB" CFLAGS="-Oz -w" >"$B/libnl.log" 2>&1 || { tail -20 "$B/libnl.log"; exit 1; }
  make -s -j"$J" lib/libnl-3.la lib/libnl-genl-3.la >>"$B/libnl.log" 2>&1 || { tail -30 "$B/libnl.log"; exit 1; }
  N=$PWD
  cd "$B/src/wpa/wpa_supplicant"
  cp "$R/os/wpa.config" .config
  make -j"$J" CC="$CC" LDFLAGS="-static -Wl,-s -Wl,--gc-sections -L$N/lib/.libs" \
    EXTRA_CFLAGS="-Oz -w -ffunction-sections -fdata-sections -I$N/include" wpa_supplicant >"$B/wpa.log" 2>&1 || { tail -30 "$B/wpa.log"; exit 1; }
  cp wpa_supplicant "$B/deps/"
)

pids=()
[ -f "$B/deps/busybox" ] || { build_busybox & pids+=($!); }
[ -f "$B/deps/wpa_supplicant" ] || { build_wpa & pids+=($!); }
for p in "${pids[@]}"; do wait "$p"; done
ls -la "$B/deps"
