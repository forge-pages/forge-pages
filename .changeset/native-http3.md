---
'forge-pages': minor
---

Forge Pages now serves HTTP/3 by default alongside HTTP/1.1 and HTTP/2 when it manages TLS. Allow the UDP port from `public_url` (default 443) through the firewall for every domain and forward it to the HTTPS listener. The production helper publishes this port automatically. For TCP only, set `tls.http3: false` and run `./fp-infra start` to remove the UDP mapping.
