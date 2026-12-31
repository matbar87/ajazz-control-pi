#!/bin/sh
# Ustawia adres otrzymany z routera.
dns() { # serwery DNS wszystkich połączonych kart, najpierw kabel
  cat /run/dns.[!w]* /run/dns.w* 2>/dev/null >/run/resolv.new
  mv /run/resolv.new /run/resolv.conf
}
case $1 in
deconfig)
  rm -f "/run/dns.$interface"
  dns
  ip addr flush dev "$interface"
  ip link set "$interface" up
  ;;
bound | renew)
  ip addr replace "$ip/${mask:-24}" dev "$interface"
  for a in $(ip -4 addr show dev "$interface" | awk '/inet /{print $2}'); do
    [ "$a" = "$ip/${mask:-24}" ] || ip addr del "$a" dev "$interface"
  done
  # Każda karta ma własną trasę, więc po wyjęciu kabla zostaje trasa przez Wi-Fi.
  case $interface in wl*) m=20 ;; *) m=10 ;; esac
  for r in $router; do ip route replace default via "$r" dev "$interface" metric $m; break; done
  for d in $dns; do echo "nameserver $d"; done >"/run/dns.$interface"
  dns
  ;;
esac
exit 0
