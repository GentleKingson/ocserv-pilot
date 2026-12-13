#!/bin/bash
# Disposable guest only. Never run against an installed node.
set -euo pipefail
[[ $PWD == /root && -f package.deb && -f old.tgz && -f new.tgz ]]
trap 'printf "{\"stage\":\"setup\",\"line\":%d,\"exit\":%d}\n" "$LINENO" "$?" >report.json' ERR
# shellcheck source=/dev/null
source /etc/os-release
[[ $VERSION_CODENAME == "$1" && $(dpkg --print-architecture) == "$2" ]]
case "$2:$(uname -m)" in amd64:x86_64|arm64:aarch64) ;; *) exit 1 ;; esac
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l
apt-get update -o APT::Update::Error-Mode=any
if dpkg-query -W ocserv; then exit 1; fi
apt-get install -y --no-remove --no-install-recommends ./package.deb sudo openconnect nginx openssl ca-certificates iproute2 python3
[[ $(dpkg-query -W -f='${Version}' ocserv) == "$3" ]]
for src in old new; do mkdir "$src"; tar xzf "$src.tgz" -C "$src"; done
umask 077
openssl req -new -x509 -nodes -newkey rsa:2048 -days 2 -subj /CN=Pilot-CA -keyout ca.key -out ca.crt \
    -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign'
openssl req -new -nodes -newkey rsa:2048 -subj /CN=localhost -keyout tls.key -out tls.csr
echo 'subjectAltName=DNS:localhost,IP:192.0.2.1' >ext
openssl x509 -req -in tls.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 1 -extfile ext -out tls.crt
openssl verify -x509_strict -purpose sslserver -verify_hostname localhost -CAfile ca.crt tls.crt
install -m644 ca.crt /usr/local/share/ca-certificates/pilot.crt
update-ca-certificates
install -m600 tls.key /etc/ocserv/
install -m644 tls.crt ca.crt /etc/ocserv/
cat >/etc/nginx/conf.d/pilot.conf <<'EOF'
server {
    listen 8443 ssl;
    ssl_certificate /root/tls.crt;
    ssl_certificate_key /root/tls.key;
    client_max_body_size 5m;
    access_log off;
    location / { proxy_pass http://127.0.0.1:8080; }
}
EOF
systemctl restart nginx
openssl rand -hex 20 > password
openssl rand -hex 20 > vpn-password
openssl rand -hex 6 > username
ocpasswd -c /etc/ocserv/passwd "$(cat username)" <vpn-password
conf=/etc/ocserv/ocserv.conf
sed -Ei '/^(route|dns|server-cert|server-key|ca-cert|ipv4-network|compression|log-level|ban-points-connection|max-ban-score) =/d' "$conf"
cat >>"$conf" <<'EOF'

server-cert = /etc/ocserv/tls.crt
server-key = /etc/ocserv/tls.key
ca-cert = /etc/ocserv/ca.crt
listen-host = 192.0.2.1
ipv4-network = 10.77.0.0
route = 198.51.100.0/255.255.255.0
compression = false
log-level = 2
max-ban-score = 80
ban-points-connection = 1
EOF
grep -qx 'use-occtl = true' "$conf"
mkdir -m700 /run/native
cat >/etc/ocserv/capture <<'EOF'
#!/bin/bash
umask 077
printf '%s\n' "$REASON" "$ID" "$USERNAME" "$DEVICE" "$IP_REAL" "$IP_REMOTE" "$IPV6_REMOTE" "$STATS_BYTES_IN" "$STATS_BYTES_OUT" "${STATS_DURATION-missing}" >"/run/native/$ID"
exec /etc/ocservpilot/disconnect-hook
EOF
chmod 700 /etc/ocserv/capture tunnel.sh
ip netns add client
ip link add wan type veth peer name peer netns client
# ocserv exempts local subnets from ban scoring. Route only the two endpoints.
ip address add 192.0.2.1/32 dev wan
ip link set wan up
ip route add 192.0.2.2/32 dev wan
ip address add 198.51.100.1/32 dev lo
ip -n client link set lo up
ip -n client link set peer up
ip -n client address add 192.0.2.2/32 dev peer
ip -n client route add 192.0.2.1/32 dev peer
if ip -n client route get 198.51.100.1; then exit 1; fi
