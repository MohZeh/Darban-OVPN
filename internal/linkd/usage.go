// Package linkd is the link service of "darban-core linkd": it serves the temporary links that hand a client its
// profile over HTTPS.
//
// A link is <sha256 of token>.meta plus <same>.ovpn in the store folder, so the service finds a link without
// keeping its token. darban keeps the whole address in <same>.url, readable by root only, so it can show a link
// again; this service never reads that file, and removes it with the link. A link works until the client it was
// made for connects to the VPN for the first time, or until it expires, whichever comes first. With connection
// events on, darban sees that connection and ends the link itself. Without them, this service looks in OpenVPN's
// management interface when it can read server.conf. Its unit hides that file and allows no unix socket, so on a
// server this tool installed, darban's five-minute check does that instead; when that misses a short connection, or
// there is no interface, the link lasts until it expires. Until then the page and the file can be opened again, so
// a mistake on the phone costs nothing. Opening the page never uses anything up: messengers fetch links for their
// previews.
//
// The process ends by itself once no link is left. SIGHUP reads the certificate again, and so does a check of its
// files every minute, so a certificate another tool renews (certbot, acme.sh, 3x-ui) reaches links that are already
// open: new connections get the new one, and a download in progress finishes on the old one. While it runs, .serving
// says so, with the program it runs, so darban adds a link without a restart, which would end a download in
// progress; it takes that back, under the link lock, the moment it decides to end.
package linkd

// Usage is the part of the help of darban-core that is about the link service.
const Usage = `
The link service (what lib/linkd.py was), run by darban-links.service:
  linkd --dir DIR --cert FILE --key FILE --host HOST --port N [--server-conf FILE] [--idle-exit SECONDS]
        [--bind 0.0.0.0|127.0.0.1] [--port-share-dir DIR] [--interval SECONDS] [--event-script FILE]
        [--cert-check SECONDS] [--deadline SECONDS]
Each request must arrive whole, headers and body, within --deadline seconds of its connection (default 20). One
address keeps at most 8 connections open; with port-share, at most 16 connections wait for OpenVPN to name their
address.
`
