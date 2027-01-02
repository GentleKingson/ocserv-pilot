#!/bin/bash
set -eu
[[ ${reason:?} == connect ]] || exit 0
[[ $INTERNAL_IP4_ADDRESS == 10.77.0.* && $CISCO_SPLIT_INC_0_ADDR == 198.51.100.0 && $CISCO_SPLIT_INC_0_MASKLEN == 24 ]]
if [[ -f /etc/ocservpilot/ocserv-configure.json ]]; then
    [[ $INTERNAL_IP4_DNS == 1.1.1.1 && $CISCO_SPLIT_INC == 1 ]]
fi
ip addr add "$INTERNAL_IP4_ADDRESS/32" dev "$TUNDEV"
ip link set "$TUNDEV" mtu 1300 up
ip route add 198.51.100.0/24 dev "$TUNDEV"
