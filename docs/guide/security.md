---
title: Security model
description: What Parker trusts, what it gives up for speed, who can reach a lab, and how to run it safely.
---

Parker is a lab tool for your own machine. It's built to bring up a
Consul or Vault topology in seconds and let you break it. It isn't a
sandbox, and it isn't a way to run Consul or Vault in production.

In one line: **anyone who can drive Parker is root on the machine its
daemon runs on.** A [rootless](rootless.md) daemon narrows that to your
own user, and [`parker machine`](macos.md) to a VM.

This page explains why it works that way, what Parker does to keep the
ways in closed, and how to run it safely.

## Who can do what

| Way in | Who can use it | What it can do |
|---|---|---|
| The daemon's socket, `/run/parker/parker.sock` | root (the socket is mode `0600`) | Everything. |
| `parker ui` | the first browser to open its sign-in link | Everything the [web UI](web-ui.md) does, including root shells in its [terminal](web-ui.md#terminal). |
| `parker daemon --listen` | anyone with the token from `parker daemon credentials` | Everything, over the network. |
| A rootless daemon | you | Everything, but only with your own user's rights, in a private network namespace. |
| `parker machine` | you, from your Mac | Everything, inside the Linux VM. |
| A node's address, with a root daemon | any process on the host | Whatever the lab's Consul, Vault and services allow. |

## Built for speed

Parker starts labs in seconds because a node isn't a container or a VM.
Each choice below makes it fast, and each one costs something.

### What a node isolates

A node is a set of Linux namespaces, not a container. It has its own:

- **Network**: interfaces, addresses, routes and firewall.
- **Processes**: `ps` and `top` in a node list only that node's
  processes, and `pkill envoy` there stops only that node's Envoy. A
  small init is PID 1 in every node, so nothing a node starts outlives
  it.
- **Hostname**: `hostname` in a node is the node's name.

Everything else is the host's: the filesystem (a node's `/proc` and
`/sys` are its own, the rest is shared), the users, and, with a root
daemon, root. Each node's files are under the lab's run directory, which
every node can read.

So a node shell from `parker exec` is a root shell on the host that sees
only the node's network and processes. Commands in it can still read and
change any file on the host.

This is the point of Parker: no images to build, no files to copy into
nodes, and your own tools work in every node. It also means a node is no
security boundary. A process in one node can reach every other node, and
the host.

### Lab processes run as root

Consul, Vault, Envoy and the [fake service](fake-service.md) run as root
under a root daemon, since they need the network namespace and, for
[transparent proxies](service-mesh.md), the firewall. They run as you
under a rootless daemon.

### Secure features are opt-in

A lab is as open as the file says. ACLs, TLS and gossip encryption are
off unless the lab turns them on (see [ACLs and TLS](acl-and-tls.md)),
because many repros don't need them and they add steps to every call.
When they're on, Parker makes fresh secrets for each lab: a random
management token, agent token and gossip key, and a lab CA of its own.

Vault clusters are initialised by Parker, which keeps the unseal keys and
root token in the lab so that it can unseal and drive them for you.

### The host reaches the lab

With a root daemon, each lab network is a bridge on the host, with the
host at its `.1`. Every process on the host can reach every node's
address, which is what makes `curl http://10.1.0.10:8500` work. On a host
with Docker, Parker adds firewall rules so that lab traffic isn't
dropped, and removes them on `parker down`. Those rules let Docker
containers, and clusters such as kind, reach the lab's nodes too, so you
can point consul-k8s or an app in a container at a lab. They also let in
another machine that routes the lab's subnet through your host. Turn on
[ACLs](acl-and-tls.md) when that matters.

A rootless daemon touches nothing on the host's network. The lab lives in
a network namespace of its own, and only `parker exec`, `port-forward`,
`proxy` and the web UI reach it.

### Binaries come from HashiCorp

Parker downloads Consul, Vault, Envoy and `consul-dataplane` from
`releases.hashicorp.com` over HTTPS. Before it uses a download, it
checks:

- that the release's `SHA256SUMS` is signed by one of HashiCorp's
  release keys, which are built into Parker, so a changed checksum list
  is refused even from a mirror (`PARKER_RELEASES_URL`);
- that the zip matches its checksum in `SHA256SUMS`.

Parker caches binaries in `~/.cache/parker/`. Under `sudo` it uses
`/var/cache/parker/` instead, which only root can write, so nothing your
user runs can swap a binary that root runs next. Whenever Parker runs as
root, it fetches a cached binary again if another user could have
changed it, and refuses a cache directory that another user can write,
such as one you point `PARKER_CACHE` at in your home directory.

A `path:` version runs the binary you point at, as is: that one is your
choice to trust.

## Lab files are code

A lab file can run any command. [Low-level nodes](low-level.md) take any
`run:` command, and [scenario](scenarios.md) `exec` steps run commands in
nodes:

```yaml
nodes:
  box:
    networks: { lan: { ip: 10.50.0.10 } }
    processes:
      anything: { run: "any command at all", restart: always }
```

With a root daemon, those commands run as root. Treat a lab file like a
shell script or a Makefile: read one before you run it, and run only lab
files you trust. The same goes for the [lab builder](lab-builder.md)'s
Run, and for running a lab's scenarios from the web UI.

## Remote daemons and the web UI

`parker daemon --listen` serves the API and the web UI over TLS 1.3, with
a certificate the daemon makes for itself, and every call needs the
daemon's token (see [remote use](remote.md)):

- The client trusts the daemon only through the certificate you give it
  in `PARKER_TLS_CA`, so it can't be tricked into talking to another
  machine.
- The token is 256 random bits, kept in `/var/lib/parker/token`
  (mode `0600`). It doesn't expire: to change it, delete the file and
  restart the daemon.
- The browser never holds the token after sign-in. It gets an
  `HttpOnly`, `SameSite=Strict` session cookie for 12 hours, and the UI
  refuses requests from other sites.
- Open links give each app its own origin under `*.parker.localhost`,
  with a sign-in link that works once, within a minute. One app can't
  read another app's cookies or Parker's.

A web UI session can do everything the token can. Its
[terminal](web-ui.md#terminal) opens root shells in nodes, and even with
the terminal off it can bring up a lab file and run scenarios, which run
any command (see [Lab files are code](#lab-files-are-code)). The
daemon's `--terminal` flag is there so a UI that other machines can reach
doesn't offer shells by surprise. It isn't a boundary: give the token,
or a signed-in browser, only to people you'd give root on that machine.

`parker ui` serves the UI on a loopback port. Its sign-in link works
once, within 10 minutes, so a link someone copies from your screen or
your browser's history is no use to them after you've signed in. Every
user on the machine can reach a loopback port, so on a machine you
share, sign in straight away, or use a rootless daemon.

## Secrets in a lab

| Secret | Where it lives |
|---|---|
| Consul management and agent tokens, gossip key | The nodes' `consul.json`, and the expanded topology, in the lab's run directory. `parker exec` puts the management token in `CONSUL_HTTP_TOKEN`. |
| Lab CA and server keys | The nodes' directories in the run directory. |
| Vault unseal keys and root token | The first Vault server's directory in the run directory, and the expanded topology. |
| Enterprise licenses | `consul.hclic` and `vault.hclic` in the run directory (mode `0600`). They're never written to the expanded topology. With a remote daemon they're sent over the API's TLS. |
| The daemon's token and TLS key | `/var/lib/parker/` (mode `0600`). |

A lab's run directory is `/var/lib/parker/run/<lab>/` with a root
daemon, and `~/.local/state/parker/run/<lab>/` with a rootless one. Run
directories are mode `0700` and the files Parker writes in them `0600`,
so only root, or you with a rootless daemon, can read a lab's secrets.
Other users on the machine can't read a lab's tokens or keys and use
them against it. Logs stay readable through `parker logs` and the web
UI; to read a [`snapshot: logs`](scenarios.md) copy yourself, use
`sudo`.

Lab secrets are made for the lab and are worth nothing outside it. Don't
put real tokens, keys or certificates in a lab file, and don't copy a
lab's secrets into anything real. `parker down --purge` deletes a lab's
run directory and everything in it.

## Do's and don'ts

**Do:**

- Run Parker on a machine that's yours: a laptop, a dev box, a VM.
- Use a [rootless](rootless.md) daemon on a machine you share with
  other people, or when you'd rather not give a tool root.
- Reach a remote daemon through an SSH tunnel or a private network such
  as Tailscale (see [remote use](remote.md#safer-tunnel-the-socket)).
- Read lab files from other people before you run them.
- Turn on ACLs and TLS when the repro is about them, or when other
  people can reach the lab.
- Take labs down when you're done with them.

**Don't:**

- Don't expose `parker daemon --listen` to the internet.
- Don't share the daemon's token, a `parker ui` link or a signed-in
  browser. Each one is root on that machine.
- Don't run `parker ui --listen` on an address other people can reach.
- Don't run Parker on a production machine, or on a host whose other
  workloads you need to protect.
- Don't use real secrets, licenses aside, in a lab.
- Don't rely on a node to contain anything. It's a network, not a
  sandbox.

## What Parker is not

- **Not a sandbox.** Nodes share the host's filesystem, processes and
  users. Use containers or VMs to contain untrusted code.
- **Not a production deployment.** Parker's Consul and Vault settings are
  made for fast repros, not for hardening. Use HashiCorp's production
  guides for real clusters.
- **Not multi-tenant.** One daemon is one trust domain: everyone who can
  use it can use every lab on it.
