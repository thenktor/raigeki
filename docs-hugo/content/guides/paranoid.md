---
title: For the Paranoid
description: How RAIGEKI_PRIVATE_GATE and a proxy that denies the same paths work together, and why a client from the local network has to arrive with a local address.
weight: 50
---

Everything on this page is an extra layer — a normal installation needs none of it.
The private endpoints already require a session, and a scrobbler key can only submit
listens. What follows is for those who want the export, the account forms and the
artwork uploads to be reachable from their own network only, and who are willing to
configure a proxy and a router for it.

Raigeki's private endpoints — the export, the password form, the API keys and the
artwork uploads, all under `/private` — are the ones a reverse proxy should not
answer to the open internet. There are two places to say that, and they are worth
combining: the proxy, which sees the connection, and Raigeki itself, which sees
the request.

## The proxy rule

```caddy
raigeki.example.org {
    # Block clients in non-private address ranges
    @public_deny {
        path /apis/listenbrainz/* /private/*
        not remote_ip private_ranges
    }
    respond @public_deny 403

    reverse_proxy 192.168.1.100:4110
}
```

The scrobble endpoint is in there for the case this page is written for: if you
read this, the scrobbler is most likely a music server in your own network —
Navidrome, Lyrion, whatever else sits behind the same router — and you never submit
a listen from a phone. Anyone who does scrobble on the go leaves
`/apis/listenbrainz/*` out of the rule; the private endpoints stay in either way,
because they change the account or hand out its data.

`private_ranges` is Caddy's shorthand for its list of private ranges — check the
documentation of the version you run, or write the ranges out explicitly if you
need a specific set (a VPN range, for example).

Then switch the second layer on:

```sh
RAIGEKI_PRIVATE_GATE=true
```

With it, `/private` answers `403` to every signed-in request that does not come
from a private address, the forms in the web interface are disabled, and the API key
list shows only the first three characters of each key. See
[RAIGEKI_PRIVATE_GATE](/reference/configuration/#raigeki_private_gate).

The point of doing both: a lost or wrong proxy rule leaves the gate standing, and
a forgotten environment variable leaves the proxy rule standing. Neither is a
substitute for the other — the proxy is the layer that sees real client addresses,
the gate is the layer that holds when nobody put a proxy in front.

## The address the proxy sees decides

Raigeki trusts the forwarded address only when the peer it talks to is itself a
private one — that is the same check the login rate limit and the access log use
(see [RAIGEKI_BIND_ADDR](/reference/configuration/#raigeki_bind_addr)). Three
consequences:

1. **The proxy has to sit on a private address**, `192.168.1.100` in the example
   above. A proxy on a public address makes every request look like it came from
   that address, and the gate then refuses everything, including for you.
2. **A client from your own network has to arrive with its own local address.**
   That is not free: a device that resolves `raigeki.example.org` to the public
   address sends its request out to the router and back in. Depending on the
   router that either does not work at all, or it works with the request
   masqueraded, or the proxy ends up seeing the public address of your connection
   — and both layers then refuse a client that is sitting in your living room.
3. **A global IPv6 address is not a private one.** If your network hands out
   global addresses over IPv6, a client reaches the proxy directly over IPv6: no
   NAT, no hairpin, and the address the gate looks at is the client's global one,
   which it refuses. Point the name at an internal address in your DNS (a ULA,
   `fd00::/8`, if you run IPv6) so the client uses that, or leave the gate off.

Two ways keep the local address: which name a client resolves, and how the router
handles a request to its own public address.

## Split DNS

Give the name a local answer: in the DNS server of your network, point
`raigeki.example.org` at the internal address of the reverse proxy
(`192.168.1.100`). Every client that uses this resolver then talks to the proxy
directly, keeps its local address, and needs no NAT trick. This works with AdGuard
Home (*DNS rewrites*), dnscrypt-proxy, Pi-hole, Unbound (`local-data`) and most
others.

Two drawbacks:

- It only works for clients that use your resolver. A phone with *private DNS*
  configured, a browser with DNS-over-HTTPS, a device with a hardcoded resolver or
  a VPN client with its own settings resolves the public address and is refused.
- The name now has two sources of truth: the public zone and the local rewrite.
  When the proxy moves, both have to be changed, and a stale rewrite breaks access
  from the network without any visible error at the server.

## Hairpin NAT

The other way is to let the router answer for its own public address and forward
that request back into the LAN. On a MikroTik router (RouterOS) the clean way is
one connection mark: two mangle rules mark the connections that aim at the
router's public address from the LAN, and the NAT rules then act on that mark —
the destination rule for every hairpin, the source rule only for the clients that
need the translation, see below.

```routeros
/ip firewall mangle
add chain=prerouting action=mark-connection new-connection-mark=hairpin-reverse-proxy \
    passthrough=yes connection-state=new connection-mark=no-mark \
    protocol=tcp dst-address-type=local in-interface-list=LAN dst-port=80,443 \
    comment="Mark hairpin connections to the reverse proxy"

add chain=prerouting action=mark-connection new-connection-mark=hairpin-reverse-proxy \
    passthrough=yes connection-state=new connection-mark=no-mark \
    protocol=udp dst-address-type=local in-interface-list=LAN dst-port=443 \
    comment="Mark hairpin connections to the reverse proxy (HTTP/3)"

/ip firewall nat
add chain=dstnat action=dst-nat to-addresses=192.168.1.100 \
    connection-mark=hairpin-reverse-proxy in-interface-list=LAN \
    comment="Hairpin dstnat to the reverse proxy"

add chain=srcnat action=masquerade connection-mark=hairpin-reverse-proxy \
    src-address=192.168.1.0/24 out-interface-list=LAN comment="Hairpin srcnat to the reverse proxy"
```

`192.168.1.100` is the reverse proxy from the example above.

The mark belongs in `mangle`: a NAT rule can *match* a connection mark but not set
one, and the mark has to exist before the NAT table decides what to do with the
packet. `connection-state=new` marks the connection once instead of every packet,
and `connection-mark=no-mark` keeps an already marked connection from being marked
a second time.

`dst-address-type=local` is a RouterOS firewall matcher: the rule matches when the
destination address is one of the router's own addresses. That is why it is a
better choice than `dst-address=<public IP>` here — with a literal address the
rule quietly stops working as soon as the provider hands out a new one, or when
the router answers to several addresses.

It also matches the router's *private* addresses, which has one consequence worth
knowing: a client in the LAN that opens the router's own web interface on port 80
or 443 would be marked and then sent to the proxy instead of the router. In
practice this rarely bites, because a MikroTik is managed with Winbox (8291) and
WebFig on 80/443 is usually switched off. If you keep it on, exclude the address in
the two marking rules — `dst-address=!192.168.1.1`, one exclusion per address,
RouterOS negates with `!` — or move WebFig to a port the hairpin rules do not
touch.

The two mangle rules are the same rule twice, once for TCP on 80 and 443 and once
for UDP on 443: a browser tries QUIC over UDP 443 first, and a connection that is
only NATed for TCP falls back to HTTP/1.1 or 2 at best.

Everything that decides *what* gets a hairpin sits in the marking rules. The NAT
rules only follow the mark, which has two effects worth knowing:

- The ports and protocols live in one place. A second protocol on the same ports
  is one more mangle rule, not a second pair of NAT rules.
- Only a real hairpin connection is masqueraded. A client from another VLAN that
  reaches the proxy by its local address — through split DNS across subnets, say —
  keeps its own address in the log and in the login rate limit, instead of
  appearing as the router.

The masquerade is what makes the return path work — but only when it has to. It
answers a detail of the connection: the client asked for the public address, so a
reply that arrives from the proxy's private address is dropped. Two cases:

- **Client and proxy in the same subnet** (the example here, both in
  `192.168.1.0/24`): the proxy answers directly, the packet never passes the
  router, and nothing can translate it back. Without the masquerade the
  connection hangs.
- **Client and proxy in different subnets**: the reply is routed, the router sees
  it and undoes the destination NAT through its connection tracking. No masquerade
  is needed then, which is what `src-address=192.168.1.0/24` in the rule above
  does: a hairpinned client from another subnet keeps its own address in the access
  log and in the login rate limit.

A hairpinned client from the proxy's subnet shows up as the router's address in
both places — and both layers still allow it, because that address is a private
one.

## Checking the result

The access log names the address Raigeki compared, on the same line as the request.
That is the quickest check, because it needs neither a key nor a session. The health
endpoint produces such a line and is logged at the default level:

```sh
curl -s -o /dev/null https://raigeki.example.org/apis/web/v1/health
```

The line carries the address: `ip=192.168.1.50` in the console format,
`"ip":"192.168.1.50"` with `RAIGEKI_ENABLE_STRUCTURED_LOGGING=true`. If it is the
client's own local address, the gate lets it through; if it names the router, the
proxy or a public address, that is what to compare with the private ranges above —
and the reason a signed-in request to `/private` answers `403`.

If an external request logs `127.0.0.1` or the proxy's private address, the
proxy did not pass the client address. With the private gate enabled, that
request is accepted as local; fix the proxy before relying on the gate.

Signed in, the same state shows in the interface: with the gate on and a request
from outside the private ranges, the password form, the key form and the export link
are disabled and say *Only from your local network*.

{{< note >}}
A client outside the network — a phone on mobile data, a laptop in a café — is
refused by design. If you need the export or the password form from there, use the
command line on the server (`add-apikey`, `reset-password`) or a VPN that puts the
client into your private range.
{{< /note >}}

## Firewall

Once everything works, the firewall is the last layer: it decides who may even
reach Raigeki's port, before any check above is asked. The examples below show the
simple case: only allow access to Raigeki from the reverse proxy.

{{< note >}}
Any other service, e.g. ssh, is cut off with the rest, so add a pass rule if you need
it before enabling the ruleset. When running in a FreeBSD jail or an LXC container
you can also access the container from the host (hypervisor) without the need for
ssh.
{{< /note >}}

The allow list is one macro in both examples, `raigeki_pass_list`, and widening it
is the whole change: a second address, another subnet —
`{ 192.168.1.100/32, 192.168.7.0/24 }` — and every host in that range can reach the
port. The rules grow with it, no second rule is needed.

### FreeBSD

`/etc/pf.conf`:

```conf
# Rules must be in order: options, ethernet, normalization, queueing, translation, filtering

##########
# macros #
##########

raigeki_port = 4110
raigeki_pass_list = "{ 192.168.1.100/32 }"

###########
# options #
###########

set skip on lo0

#################
# normalization #
#################

match in all scrub (reassemble tcp)

#############
# filtering #
#############

block in
pass out

# allow tcp connections to raigeki
pass in proto tcp from $raigeki_pass_list to port $raigeki_port keep state
```

Check the file before enabling it — `pfctl -nf` parses the rules without applying
them, and a mistake in a remote ruleset locks the box out:

```sh
pfctl -nf /etc/pf.conf
service pf enable
service pf start
```

### Alpine Linux

The firewall of an Alpine Linux installation is nftables through its `nftables` package,
and `/etc/nftables.nft` is the file `rc-service nftables start` reads.

```conf
#!/usr/sbin/nft -f
# flush the ruleset, so the file is the whole truth

flush ruleset

define raigeki_port = 4110
define raigeki_pass_list = { 192.168.1.100 }

table inet filter {
    chain input {
        type filter hook input priority 0; policy drop;

        # loopback first: local traffic must not answer to the firewall
        iifname "lo" accept

        # keep established connections alive across rule reloads
        ct state established,related accept

        # allow tcp connections to raigeki
        ip saddr $raigeki_pass_list tcp dport $raigeki_port accept
    }

    chain forward {
        type filter hook forward priority 0; policy drop;
    }

    chain output {
        type filter hook output priority 0; policy accept;
    }
}
```

The ruleset is `inet`, so it covers IPv4 and IPv6 with one table.

```sh
apk add nftables
rc-update add nftables default
rc-service nftables start
```

A ruleset mistake on a remote box locks you out of it — test with
`nft -c -f /etc/nftables.nft` before the first start, and keep a console open while
reloading.

