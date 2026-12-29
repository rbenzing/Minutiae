#!/bin/bash
# Runs minutiae against a simulated phone on a real USB stack, without a phone.
#
#   GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o <bin>/minutiae ./cmd/minutiae
#   GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o <bin>/usbphone ./tools/usbphone
#   docker build -f tools/fixtures/Dockerfile.recover -t minutiae-recover-fixtures tools/fixtures
#   docker run --rm --network none -v <bin>:/bins:ro -v "$PWD/tools/usbphone:/src:ro" minutiae-recover-fixtures bash /src/run.sh
#
# Everything happens in a QEMU guest (no KVM, no --privileged): its kernel plays both sides of a USB cable (dummy_hcd),
# usbphone answers on the device side, and minutiae uses the port that the kernel's own driver makes of it: qcserial for
# a Qualcomm phone in emergency mode, cdc_acm for a phone with an AT port. It proves the port code and the exchange on
# Linux; it proves nothing about a real phone or about Windows.
set -euo pipefail

kver=$(basename /lib/modules/*)
rd=$(mktemp -d)
trap 'rm -rf "$rd" "$rd.gz" "$rd.log"' EXIT
mkdir -p "$rd"/{bin,dev,proc,sys,mods,cases,tmp}
cp "$(command -v busybox)" /bins/minutiae /bins/usbphone "$rd/bin/"
for a in sh mount mkdir rmdir rm ln ls cat echo sleep insmod stty kill grep poweroff; do ln -s busybox "$rd/bin/$a"; done
for m in dummy_hcd libcomposite usb_f_serial usb_f_acm qcserial cdc_acm; do
  modprobe -S "$kver" -d / --show-depends "$m" | awk '$1=="insmod"{print $2}'
done | awk '!seen[$0]++' | while read -r p; do
  cp "$p" "$rd/mods/"
  echo "/mods/$(basename "$p")"
done >"$rd/modules.list"

cat >"$rd/init" <<'EOT'
#!/bin/busybox sh
export PATH=/bin HOME=/tmp
mount -t proc none /proc; mount -t sysfs none /sys; mount -t devtmpfs none /dev; mount -t tmpfs none /tmp
while read -r m; do insmod "$m" || echo "BAD insmod $m"; done </modules.list
mount -t configfs none /sys/kernel/config
g=/sys/kernel/config/usb_gadget/phone

expect() { # <name> <exit code> <text> <command...>
  local name=$1 want=$2 text=$3 out rc
  shift 3
  out=$("$@" 2>&1); rc=$?
  echo "--- $name: exit $rc"; echo "$out"
  if [ $rc = "$want" ] && echo "$out" | grep -qF -e "$text"; then echo "GOOD $name"; else echo "BAD $name: wanted exit $want and '$text'"; fi
}
plug() { # <vendor> <product> <function> <host port> <phone>
  mkdir -p $g/strings/0x409 $g/configs/c.1 $g/functions/$3.0
  echo $1 >$g/idVendor; echo $2 >$g/idProduct
  echo "Simulated phone" >$g/strings/0x409/product; echo SIM1 >$g/strings/0x409/serialnumber
  ln -s $g/functions/$3.0 $g/configs/c.1/
  stty -F /dev/ttyGS0 raw -echo
  usbphone $5 /dev/ttyGS0 >/tmp/phone.log 2>&1 &
  phone=$!
  echo dummy_udc.0 >$g/UDC
  i=0; while [ ! -e $4 ] && [ $i -lt 50 ]; do sleep 0.2; i=$((i+1)); done
  [ -e $4 ] || echo "BAD no $4 for $5"
}
unplug() {
  echo "--- the phone saw"; cat /tmp/phone.log
  echo "" >$g/UDC; kill $phone; wait $phone 2>/dev/null
  rm $g/configs/c.1/*.0; rmdir $g/configs/c.1 $g/functions/* $g/strings/0x409 $g
}

# The kernel echoes to the phone what it says until the port is set to raw, just after the open, and so spoils its Hello
# (seen here on 2026-12-29; docs/limitations/acquisition.md). It keeps the settings of a port name, so they are made first.
plug 0x05c6 0x9008 gser /dev/ttyUSB0 silent
stty -F /dev/ttyUSB0 raw -echo
unplug

expect new 0 T1 minutiae case new --dir /cases --id T1 --examiner Test
id="minutiae serial identify --case /cases/T1 --allow-device-write"

plug 0x05c6 0x9008 gser /dev/ttyUSB0 sahara2
expect list 0 /dev/ttyUSB0 minutiae serial list
expect at-is-refused 2 "--protocol sahara" $id --port /dev/ttyUSB0
expect version-2 0 0x000460e100200031 $id --port /dev/ttyUSB0 --protocol sahara
expect hello-is-gone 3 "says it once" $id --port /dev/ttyUSB0 --protocol sahara
unplug
plug 0x05c6 0x9008 gser /dev/ttyUSB0 sahara3
expect version-3 0 0x001ca0e1 $id --port /dev/ttyUSB0 --protocol sahara --json
unplug
plug 0x04e8 0x6860 acm /dev/ttyACM0 at
expect at 0 490154203237518 $id --port /dev/ttyACM0
unplug
expect verify 0 OK minutiae case verify --case /cases/T1
echo GUEST-DONE
poweroff -f
EOT
chmod +x "$rd/init"
(cd "$rd" && find . | cpio -o -H newc --quiet | gzip -n -1) >"$rd.gz"
timeout 300 qemu-system-x86_64 -accel tcg -m 384 -smp 1 -nographic -no-reboot -nic none \
  -kernel "/boot/vmlinuz-$kver" -initrd "$rd.gz" -append "console=ttyS0 panic=-1 loglevel=4" >"$rd.log" 2>&1 || true
tr -d '\r' <"$rd.log"
grep -aq '^GUEST-DONE' "$rd.log" && ! grep -aq '^BAD' "$rd.log" && [ "$(grep -ac '^GOOD' "$rd.log")" = 8 ] || { echo "RUN FAILED"; exit 1; }
echo "RUN PASSED"
