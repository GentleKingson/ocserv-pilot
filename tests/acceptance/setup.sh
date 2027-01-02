#!/bin/bash
# Disposable guest only. Never run against an installed node.
set -euo pipefail
[[ $PWD == /root && -f versions && ( -f package.deb || -f package.rpm ) ]]
exec 3>&2 >/dev/null 2>&1
trap 'echo "setup.sh:$LINENO failed" >&3' ERR
# shellcheck source=/dev/null
source /etc/os-release
case "$2:$(uname -m)" in amd64:x86_64|arm64:aarch64) ;; *) exit 1 ;; esac
[[ $4 == container || $4 == vm ]]
if [[ $4 == vm && ${5:-} == resume ]]; then
    [[ -f package.rpm && $ID${VERSION_ID%%.*} == "$1" ]]
elif [[ -f package.rpm ]]; then
    [[ $ID${VERSION_ID%%.*} == "$1" ]]
    if rpm -q ocserv; then exit 1; fi
    [[ $(rpm -qp package.rpm) == "ocserv-$3.$(uname -m)" ]]
    dnf -y install epel-release
    dnf -y --enablerepo=crb --setopt=install_weak_deps=False install dnf-plugins-core \
        sudo openconnect nginx openssl ca-certificates iproute python3 util-linux /usr/sbin/alternatives \
        shadow-utils policycoreutils procps-ng diffutils findutils gawk tar caddy /usr/bin/curl
    dnf config-manager --set-enabled crb
    if [[ $4 == vm ]]; then echo '127.0.0.1 github.com' >>/etc/hosts; fi
else
    [[ $VERSION_CODENAME == "$1" && $(dpkg --print-architecture) == "$2" ]]
    export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l
    if dpkg-query -W ocserv; then exit 1; fi
    apt-get install -y --no-remove --no-install-recommends curl sudo openconnect nginx openssl ca-certificates iproute2 python3
fi
if [[ $4 == vm ]]; then
    [[ -f package.rpm && $(getenforce) == Enforcing ]]
    setsebool httpd_can_network_connect on
    if systemctl is-active --quiet firewalld; then
        firewall-cmd --add-port=443/tcp
        firewall-cmd --zone=trusted --add-source=10.77.0.0/24
    fi
fi
mkdir -m700 /run/native
ip netns add client
ip link add wan type veth peer name peer netns client
if systemctl is-active --quiet NetworkManager; then nmcli device set wan managed no; fi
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
if [[ $4 == vm && ${5:-} == resume ]]; then exit 0; fi
umask 077
openssl req -new -x509 -nodes -newkey rsa:2048 -days 2 -subj /CN=Pilot-CA -keyout ca.key -out ca.crt \
    -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign'
openssl req -new -nodes -newkey rsa:2048 -subj /CN=localhost -keyout tls.key -out tls.csr
echo 'subjectAltName=DNS:localhost,IP:192.0.2.1' >ext
openssl x509 -req -in tls.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 1 -extfile ext -out tls.crt
openssl verify -x509_strict -purpose sslserver -verify_hostname localhost -CAfile ca.crt tls.crt
if [[ -f package.rpm ]]; then
    install -m644 ca.crt /etc/pki/ca-trust/source/anchors/pilot.crt
    update-ca-trust extract
else
    install -m644 ca.crt /usr/local/share/ca-certificates/pilot.crt
    update-ca-certificates
fi
cat >/etc/nginx/conf.d/pilot.conf <<'EOF'
server {
    listen 8443 ssl;
    ssl_certificate /etc/nginx/tls.crt;
    ssl_certificate_key /etc/nginx/tls.key;
    client_max_body_size 5m;
    access_log off;
    location / { proxy_pass http://127.0.0.1:8080; }
}
EOF
# Only the disposable guest resolves github.com to this loopback listener.
read -r baseline current <versions
latest=$current
if [[ $current == *-rc.* ]]; then latest=$baseline; fi
release=/GentleKingson/ocserv-pilot/releases
dir=/var/www/pilot$release/download/v$current
install -d -m755 "$dir"
install -m644 install.sh /var/www/pilot/install.sh
install -m644 candidate.sha256 "$dir/SHA256SUMS"
asset=/var/www/pilot/GentleKingson/ocserv-pkg/releases/download/$(<ocserv-asset)
install -d -m755 "$(dirname "$asset")"
install -m644 /dev/null "$asset"
tuner=/var/www/pilot/GentleKingson/ocserv-tuner/releases/download/v0.2.2
install -d -m755 "$tuner"
install -m644 tuner/* "$tuner/"
if [[ -f package.rpm ]]; then
    evr=${current/-rc./-0.rc.}
    if [[ $evr == "$current" ]]; then evr+=-1; fi
    install -m644 ocservpilot-{server,agent}-"$evr.$(uname -m).rpm" "$dir/"
else
    install -m644 ocservpilot-{server,agent}_"$current"_"$2".deb "$dir/"
fi
openssl req -new -nodes -newkey rsa:2048 -subj /CN=github.com -keyout github.key -out github.csr
echo 'subjectAltName=DNS:github.com' >ext
openssl x509 -req -in github.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 1 -extfile ext -out github.crt
install -m600 {tls,github}.{key,crt} /etc/nginx/
cat >/etc/nginx/conf.d/releases.conf <<EOF
server {
    listen 127.0.0.1:443 ssl;
    server_name github.com;
    ssl_certificate /etc/nginx/github.crt;
    ssl_certificate_key /etc/nginx/github.key;
    root /var/www/pilot;
    access_log off;
    location = $release/latest { return 302 $release/tag/v$latest; }
    location = $release/tag/v$latest { return 200 'v$latest'; }
}
EOF
if [[ $4 == vm ]]; then restorecon -R /etc/nginx /var/www/pilot; fi
systemctl restart nginx
[[ $(curl -fsS --max-time 10 -w '%{remote_ip}' -o downloaded.sha256 \
    "https://github.com$release/download/v$current/SHA256SUMS") == 127.0.0.1 ]]
cmp candidate.sha256 downloaded.sha256
openssl rand -hex 20 > vpn-password
openssl rand -hex 6 > username
install -Dm755 tunnel.sh /usr/local/bin/pilot-tunnel
if [[ $4 == vm ]]; then restorecon /usr/local/bin/pilot-tunnel; fi
python3 -c 'import guest; guest.bootstrap()' >&3
if [[ -f package.rpm ]]; then
    [[ $(rpm -q ocserv) == "ocserv-$3.$(uname -m)" ]]
else
    [[ $(dpkg-query -W -f='${Version}' ocserv) == "$3" ]]
fi
install -m644 ca.crt /etc/ocserv/
openssl rand -hex 20 > password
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
cat >/etc/ocserv/capture <<'EOF'
#!/bin/bash
umask 077
printf '%s\n' "$REASON" "$ID" "$USERNAME" "$DEVICE" "$IP_REAL" "$IP_REMOTE" "$IPV6_REMOTE" "$STATS_BYTES_IN" "$STATS_BYTES_OUT" "${STATS_DURATION-missing}" >"/run/native/$ID"
exec /etc/ocservpilot/disconnect-hook
EOF
chmod 700 /etc/ocserv/capture
