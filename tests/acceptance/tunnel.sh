#!/bin/bash
set -eu
[[ ${reason:?} == connect ]] || exit 0
[[ $INTERNAL_IP4_ADDRESS == 10.77.0.* && $CISCO_SPLIT_INC_0_ADDR == 198.51.100.0 && $CISCO_SPLIT_INC_0_MASKLEN == 24 ]]
umask 077
method=missing
if [[ -n ${CISCO_CSTP_OPTIONS:-} ]]; then
    method=off
    while IFS= read -r option; do
        [[ $option == X-CSTP-Content-Encoding=* ]] || continue
        if [[ $method == off && $option =~ ^X-CSTP-Content-Encoding=(oc-lz4|lzs)$ ]]; then
            method=${BASH_REMATCH[1]}
        else
            method=invalid
        fi
    done <<<"$CISCO_CSTP_OPTIONS"
fi
printf '%s\n' "$method" > "${0%/*}/cstp-method"
ip addr add "$INTERNAL_IP4_ADDRESS/32" dev "$TUNDEV"
ip link set "$TUNDEV" mtu 1300 up
ip route add 198.51.100.0/24 dev "$TUNDEV"
