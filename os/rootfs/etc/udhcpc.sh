#!/bin/sh
# Ustawia adres otrzymany z routera.
case $1 in
deconfig)
  ip addr flush dev "$interface"
  ip link set "$interface" up
  ;;
bound | renew)
  ip addr replace "$ip/${mask:-24}" dev "$interface"
  for a in $(ip -4 addr show dev "$interface" | awk '/inet /{print $2}'); do
    [ "$a" = "$ip/${mask:-24}" ] || ip addr del "$a" dev "$interface"
  done
  for r in $router; do ip route replace default via "$r" dev "$interface"; break; done
  for d in $dns; do echo "nameserver $d"; done >/run/resolv.new
  mv /run/resolv.new /run/resolv.conf
  ;;
esac
exit 0
