#!/bin/sh
set -eu
image="ruuvi-dash:verify-$$"
docker compose config --quiet
docker build -t "$image" .
id=$(docker run -d -p 127.0.0.1::8000 -v /data -e RUUVIDASH_ACCEL_UNIT=mg "$image")
trap 'docker logs "$id"; docker rm -fv "$id" >/dev/null; docker image rm "$image" >/dev/null' EXIT
ready() {
  url=http://$(docker port "$id" 8000/tcp)
  echo "Checking $url"
  curl -fsS --retry 8 --retry-all-errors --retry-delay 1 "$url/healthz" | grep -q '"ok"'
}
ready
curl -fsS "$url/" | grep -q '/assets/'
ack=$(curl -fsS -H 'Content-Type: application/json' -H 'Authorization: example-sender' --data-binary @testdata/gateway.json "$url/request")
for expected in '"status":"success"' '"data":{' '"12:AB:34":{' '"pressure":101.325' '"accelX":null'; do
  echo "$ack" | grep -Fq "$expected"
done
curl -fsS -H 'Content-Type: application/json' --data-binary \
  '{"data":{"gw_mac":"14:AB:53:BC:53","tags":{"34:BC:45":{"id":"34:BC:45","temperature":21,"humidity":48,"pressure":99580,"accelX":0,"accelY":-600,"accelZ":800}}}}' \
  "$url/request" | grep -q '"status":"success"'
docker restart "$id" >/dev/null
ready
code=$(curl -sS -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -H 'Authorization: example-sender' \
  --data-binary '{"data":{"gw_mac":"another","tags":{}}}' "$url/request")
test "$code" = 403
curl -fsS -H 'Content-Type: application/json' --data-binary '{"data":{"gw_mac":"14:AB:53:BC:53","tags":{}}}' "$url/request" | grep -q '"pressure":99.58'
overview=$(curl -fsS "$url/api/overview")
for expected in '34:BC:45' '"accelX":0' '"accelY":-0.6' '"accelZ":0.8' '"acceleration":1'; do
  echo "$overview" | grep -Fq "$expected"
done
# Energy must remain disabled by default.
curl -fsS "$url/api/energy" | grep -Fq '"enabled":false'
echo "Container restart check passed"

# Energy price persistence across Docker restart using a local containerised stub feed.
net="ruuvi-energy-net-$$"
stub_id=""
energy_id=""
cleanup_energy() {
  [ -n "$energy_id" ] && docker rm -fv "$energy_id" >/dev/null 2>&1 || true
  [ -n "$stub_id" ] && docker rm -fv "$stub_id" >/dev/null 2>&1 || true
  docker network rm "$net" >/dev/null 2>&1 || true
  docker logs "$id" 2>/dev/null || true
  docker rm -fv "$id" >/dev/null 2>&1 || true
  docker image rm "$image" >/dev/null 2>&1 || true
}
trap cleanup_energy EXIT

docker network create "$net" >/dev/null
stub_dir=$(mktemp -d)
trap 'rm -rf "$stub_dir"; cleanup_energy' EXIT
now_q=$(( ($(date +%s) / 900) * 900 ))
{
  printf '{"success":true,"data":{"fi":['
  i=0
  while [ "$i" -lt 48 ]; do
    ts=$((now_q + i * 900))
    [ "$i" -gt 0 ] && printf ','
    printf '{"timestamp":%d,"price":75.5}' "$ts"
    i=$((i + 1))
  done
  printf ']}}\n'
} > "$stub_dir/price"
mkdir -p "$stub_dir/api/nps"
mv "$stub_dir/price" "$stub_dir/api/nps/price"

stub_id=$(docker run -d --network "$net" --network-alias stub -v "$stub_dir:/www:ro" node:26-alpine \
  node -e 'require("http").createServer((q,s)=>{s.writeHead(200,{"Content-Type":"application/json"});s.end(require("fs").readFileSync("/www/api/nps/price"))}).listen(8080)')
energy_id=$(docker run -d --network "$net" -p 127.0.0.1::8000 -v /data \
  -e RUUVIDASH_LOCAL_BRIDGE="$(docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' "$net")" \
  -e RUUVIDASH_PASSWORD=smoke-pass \
  -e RUUVIDASH_ELERING_URL=http://stub:8080 \
  -e RUUVIDASH_PORSSISAHKO_URL=http://stub:8080 \
  "$image")
eurl=http://$(docker port "$energy_id" 8000/tcp)
curl -fsS --retry 8 --retry-all-errors --retry-delay 1 "$eurl/healthz" | grep -q '"ok"'
headers_file="$stub_dir/headers.txt"
curl -fsS -D "$headers_file" -H 'Content-Type: application/json' -H 'X-Ruuvi-Login: 1' \
  --data-binary '{"password":"smoke-pass"}' "$eurl/api/login" | grep -q '"ok":true'
cookie=$(tr -d '\r' < "$headers_file" | sed -n 's/^Set-Cookie: \([^;]*\);.*/\1/p' | head -n 1)
csrf=$(curl -fsS -H "Cookie: $cookie" "$eurl/api/overview" | sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p')
curl -fsS -H "Cookie: $cookie" -H 'Content-Type: application/json' -H "X-CSRF-Token: $csrf" \
  --data-binary '{"enabled":true,"public_visible":true,"area":"FI","price_source":"elering","forecast_source":"","vat_percent":25.5,"margin_c":0.5,"transfer_day_c":4.0,"tax_c":2.8,"comfort_floor":10,"frost_floor":5}' \
  "$eurl/api/admin/energy" | grep -q '"ok":true'
# The public snapshot needs a visible sensor, even with public energy enabled.
curl -fsS "$eurl/api/energy" | grep -Fq '"enabled":false'
curl -fsS -H 'Content-Type: application/json' --data-binary @testdata/gateway.json "$eurl/request" | grep -q '"status":"success"'
# Wait for poller to store stub prices.
ok_prices=0
for _ in 1 2 3 4 5 6 7 8 9 10; do
  if curl -fsS "$eurl/api/energy" | grep -Fq '"allInC":'; then
    ok_prices=1
    break
  fi
  sleep 1
done
test "$ok_prices" = 1
# Stop stub before restart so prices MUST come from SQLite after restart!
docker rm -fv "$stub_id" >/dev/null
stub_id=""
docker restart "$energy_id" >/dev/null
eurl=http://$(docker port "$energy_id" 8000/tcp)
curl -fsS --retry 8 --retry-all-errors --retry-delay 1 "$eurl/healthz" | grep -q '"ok"'
curl -fsS "$eurl/api/energy" | grep -Fq '"allInC":'
echo "Energy price restart persistence check passed"
