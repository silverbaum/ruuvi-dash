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
  curl -fsS --retry 8 --retry-connrefused --retry-delay 1 "$url/healthz" | grep -q '"ok"'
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
echo "Container restart check passed"
