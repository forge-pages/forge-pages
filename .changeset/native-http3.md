---
'forge-pages': minor
---

Forge Pages now serves HTTP/3 by default alongside HTTP/1.1 and HTTP/2 when it manages TLS. Allow UDP 443 through the firewall and forward it to the HTTPS listener. The production Compose stack publishes this port. Set `tls.http3: false` to disable HTTP/3.
