---
'forge-pages': patch
---

Lists load faster for accounts that aren't server admins. The server now asks the forge about up to ten repositories, namespaces or members at a time instead of one after the other, and a change to one project no longer discards the cached permissions of all the others. Discovering repositories takes fewer round trips for identities with many of them. The dashboard and the viewer sign-in are sent compressed, which cuts their first download to less than a third.
