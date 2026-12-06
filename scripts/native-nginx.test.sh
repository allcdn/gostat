#!/bin/sh
set -eu

conf=$(cd "$(dirname "$0")/../deploy/native" && pwd)/nginx-gostat.conf
tls=$(mktemp -d)
trap 'rm -rf "$tls"' EXIT
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 \
    -subj '/CN=gostat.test' -addext 'subjectAltName=DNS:gostat.test' \
    -keyout "$tls/key.pem" -out "$tls/cert.pem" >/dev/null

# 两个监听器、回显上游和 curl 仅共用此容器的回环网络。
docker run --rm -i --network none \
    --mount "type=bind,source=$conf,target=/fixture/gostat.conf,readonly" \
    --mount "type=bind,source=$tls,target=/fixture/tls,readonly" \
    --entrypoint sh "${GOSTAT_NGINX_TEST_IMAGE:-nginx:alpine}" -eu <<'TEST'
mkdir -p /tmp/webroot/.well-known/acme-challenge
printf 'webroot-token' >/tmp/webroot/.well-known/acme-challenge/file-token
cat >/tmp/nginx.conf <<'NGINX'
worker_processes 1;
error_log stderr warn;
events { worker_connections 64; }
http {
    log_format probe '$server_name $request_uri';
    access_log /tmp/access.log probe;
    server {
        listen 127.0.0.1:18081;
        access_log off;
        location / { return 200 "$request_method $request_uri"; }
        location = /api/collect {
            add_header Probe-Method    $request_method;
            add_header Probe-Host      $http_host;
            add_header Probe-Proto     $http_x_forwarded_proto;
            add_header Probe-XFF       $http_x_forwarded_for;
            add_header Probe-Real-IP   $http_x_real_ip;
            add_header Probe-Forwarded $http_forwarded;
            add_header Probe-Site-Key  $http_x_site_key;
            add_header Probe-Peer      $remote_addr;
            add_header Access-Control-Allow-Origin $http_origin;
            add_header Access-Control-Allow-Methods $http_access_control_request_method;
            return 204;
        }
    }
    server {
        listen 127.0.0.1:18080;
        listen 127.0.0.1:18443 ssl;
        server_name gostat.test;
        ssl_certificate /fixture/tls/cert.pem;
        ssl_certificate_key /fixture/tls/key.pem;
        root /tmp/webroot;
        access_log /tmp/panel-access.log probe;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        location ~* \.(js|css)$ { return 418; }
        include /fixture/gostat.conf;
        location ~ ^/\.well-known/acme-challenge/panel- { return 200 panel-token; }
    }
    server {
        listen 127.0.0.1:18080;
        server_name control.test;
        return 200 control;
    }
}
NGINX

nginx -v
nginx -t -c /tmp/nginx.conf
nginx -c /tmp/nginx.conf

request() {
    curl -sS --max-time 5 --noproxy '*' --cacert /fixture/tls/cert.pem \
        --resolve gostat.test:18080:127.0.0.1 --resolve gostat.test:18443:127.0.0.1 "$@"
}
expect() {
    if [ "$1" != "$2" ]; then
        printf 'expected <%s>, got <%s>\n' "$1" "$2" >&2
        exit 1
    fi
}
expect_header() {
    actual=$(sed -n "s/^$1: //p" /tmp/headers | tr -d '\r')
    expect "$1=$2" "$1=$actual"
}

http=http://gostat.test:18080
https=https://gostat.test:18443
origin=https://publisher.test
for path in / /login /analysis/trend /tracker-test /api/health /api/ready /api/admin/bootstrap \
            '/assets/tracker.js?v=probe' /assets/app.js /assets/app.css; do
    expect "GET $path" "$(request -f "$http$path")"
done

for url in "$http" "$https"; do
    status=$(request --interface 127.0.0.2 -H "Origin: $origin" \
        -H 'X-Forwarded-Proto: invalid' -H 'Forwarded: for=192.0.2.1' \
        -H 'X-Forwarded-For: 192.0.2.2, 192.0.2.3' -H 'X-Real-IP: 192.0.2.4' \
        -H 'X-Site-Key: probe' -H 'Content-Type: application/json' -d '{}' \
        -D /tmp/headers -o /dev/null -w '%{http_code}' "$url/api/collect")
    expect 204 "$status"
    expect_header Probe-Method POST
    expect_header Probe-Host "${url#*://}"
    expect_header Probe-Proto "${url%%:*}"
    expect_header Probe-XFF 127.0.0.2
    expect_header Probe-Real-IP 127.0.0.2
    expect_header Probe-Forwarded ''
    expect_header Probe-Site-Key probe
    expect_header Probe-Peer 127.0.0.1
    expect_header Access-Control-Allow-Origin "$origin"
done

status=$(request -X OPTIONS -H "Origin: $origin" -H 'Access-Control-Request-Method: POST' \
    -D /tmp/headers -o /dev/null -w '%{http_code}' "$https/api/collect")
expect 204 "$status"
expect_header Probe-Method OPTIONS
expect_header Access-Control-Allow-Origin "$origin"
expect_header Access-Control-Allow-Methods POST

expect 403 "$(request -H 'Authorization: Bearer probe' -o /dev/null -w '%{http_code}' "$https/metrics?token=probe")"
expect panel-token "$(request -f "$http/.well-known/acme-challenge/panel-probe")"
expect webroot-token "$(request -f "$http/.well-known/acme-challenge/file-token")"
expect control "$(request -f -H 'Host: control.test' "$http/control")"
expect 'control.test /control' "$(cat /tmp/access.log)"
test ! -s /tmp/panel-access.log
echo 'Native Nginx site checks passed.'
TEST
