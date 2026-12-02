#!/bin/bash
# Publishes HELIOS on the gateway (203.0.113.50) as https://apm.example.com, VPN only:
# Cloudflare DNS (A -> 192.0.2.1, unproxied), a Let's Encrypt certificate over
# DNS-01, and the nginx site. Idempotent; run as root on the gateway:
#
#   scp -r deploy/gateway ikhtiyor@203.0.113.50:/tmp/helios-gw
#   ssh -t ikhtiyor@203.0.113.50 sudo bash /tmp/helios-gw/gateway-site.sh
#
# Unproxied, because Cloudflare's edge cannot reach 192.0.2.1: a proxied
# record would answer 522 to everyone. DNS-01, because Let's Encrypt cannot
# reach a VPN-only listener over HTTP. A failed `nginx -t` restores the
# previous site.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
# HELIOS_DOMAIN and HELIOS_GATEWAY_IP override the defaults below. The nginx
# site is read from "$domain.conf" next to this script: copy it under your own
# domain and set the swarm node addresses in it before running.
domain=${HELIOS_DOMAIN:-apm.example.com}
zone=${domain#*.}
ip=${HELIOS_GATEWAY_IP:-192.0.2.1}
creds=/root/.secrets/cloudflare.ini

# --- DNS -----------------------------------------------------------------------
token=$(sed -nE 's/^dns_cloudflare_api_token *= *//p' "$creds")
cf() { curl -fsS -H "Authorization: Bearer $token" -H "Content-Type: application/json" "$@"; }
zone_id=$(cf "https://api.cloudflare.com/client/v4/zones?name=$zone" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["result"][0]["id"])')
rec=$(cf "https://api.cloudflare.com/client/v4/zones/$zone_id/dns_records?type=A&name=$domain" |
    python3 -c 'import json,sys; r=json.load(sys.stdin)["result"]; print(r[0]["id"] if r else "")')
body="{\"type\":\"A\",\"name\":\"$domain\",\"content\":\"$ip\",\"ttl\":300,\"proxied\":false,\"comment\":\"HELIOS APM - VPN only, keep unproxied\"}"
if [ -n "$rec" ]; then
    cf -X PUT "https://api.cloudflare.com/client/v4/zones/$zone_id/dns_records/$rec" --data "$body" >/dev/null
else
    cf -X POST "https://api.cloudflare.com/client/v4/zones/$zone_id/dns_records" --data "$body" >/dev/null
fi
echo "DNS: $domain A $ip (DNS only)"

# --- certificate ----------------------------------------------------------------
certbot certonly --non-interactive --agree-tos --keep-until-expiring \
    --dns-cloudflare --dns-cloudflare-credentials "$creds" \
    --dns-cloudflare-propagation-seconds 30 -d "$domain"

# --- nginx -----------------------------------------------------------------------
site=/etc/nginx/sites-available/$domain
backup=$(mktemp)
had_site=0
[ -f "$site" ] && cp -a "$site" "$backup" && had_site=1
install -m 0644 "$here/$domain.conf" "$site"
ln -sf "$site" "/etc/nginx/sites-enabled/$domain"
if ! nginx -t; then
    if [ "$had_site" = 1 ]; then cp -a "$backup" "$site"; else rm -f "$site" "/etc/nginx/sites-enabled/$domain"; fi
    echo "nginx -t failed; previous configuration restored" >&2
    exit 1
fi
systemctl reload nginx
rm -f "$backup"
echo "https://$domain is live on $ip (VPN only)"
