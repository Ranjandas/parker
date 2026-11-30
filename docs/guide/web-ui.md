---
title: Web UI
description: Watch labs live in the browser, see the topology, open Consul and service UIs, read logs, inject faults and run scenarios.
---

`parker ui` opens Parker's dashboard in your browser:

```console
$ parker ui examples/mesh-federation.yaml
parker web UI on http://127.0.0.1:40121 (daemon: /run/parker/parker.sock)
open: http://127.0.0.1:40121/#token=...&lab=meshfed
```

It works the same with a local or a [remote](remote.md) daemon, with no
certificate warning in the browser. Stop it with Ctrl-C.

| Flag | Effect |
|---|---|
| `--no-open` | Print the link instead of opening a browser. |
| `--listen ADDR` | Where to serve the UI; default a free loopback port. Keep it on loopback: anyone who can reach it can use the link. |

The link signs in one browser, once, within 10 minutes, and only while that
`parker ui` runs. For another browser, run `parker ui` again. Once signed in,
reloading or reopening the page keeps you signed in.
Anyone with the link can use the UI as you would, so keep it to
yourself (see [security model](security.md#remote-daemons-and-the-web-ui)).

## What it shows

- **Labs**: every lab, running or down.
- **Overview**: a live table of nodes and processes by datacenter and
  Vault cluster, with Consul health and leaders, each Vault server's
  active, standby or sealed state, and problems called out at the top.
  The activity feed notes a new leader or active server, and a server
  sealed or unsealed.
- **Topology**: the lab drawn as an architecture diagram, with
  datacenters and partitions, each node with its processes, which
  services call which (and through which gateways), and federation and
  peering links. Health is live: when a sidecar fails, the paths through
  it turn red and say why. Drag to pan, scroll to zoom, and pick a node
  for its details.

  Each path is one line through its gateways: a call through a
  terminating gateway is drawn once, caller to gateway to service, and
  each hop with room carries the path's label (such as `api :9091`) so
  you can follow it from end to end. A
  failover path is a dotted line until every primary path is broken,
  then it flows; a gateway that only failover uses (like the peer's
  terminating gateway in
  [terminating-failover.yaml](https://github.com/Ranjandas/parker/blob/main/examples/terminating-failover.yaml))
  has only that dotted line.

  Ingress and API gateways take traffic from outside the lab: a globe
  (*internet*: browsers, curl) sits beside each datacenter that has
  them, with one line into each gateway labelled with its listeners
  (such as `:8081 http`).

  [Vault](vault.md) clusters are drawn like datacenters, each server
  with its active, standby or sealed state. When products use each
  other, a dashed *product link* joins them, from the user to the one
  it uses: `Connect CA` from a Consul datacenter to the Vault cluster
  that is its [Connect CA](vault.md#vault-as-the-connect-ca), and
  `Consul storage` from a Vault cluster to the datacenter that holds
  its data, `registered` from a Vault cluster to the datacenter it
  [registers in](vault.md#registering-in-consul), `secrets engine` from
  a Vault cluster to the datacenter whose
  [ACL tokens it mints](vault.md#consul-secrets-engine), and
  `auto-unseal` from a Vault cluster to the one it
  [auto-unseals with](vault.md#transit-auto-unseal), and
  `performance replication` or `DR replication` from a
  [replication](vault.md#replication) secondary to its primary, as set
  up at start (each active server's role says where replication stands
  after a failover). The **Product links**
  button hides them.
- **Node pages**: processes, health checks, `describe`, and a streaming
  log viewer with a filter, warnings and errors highlighted, and a log
  level control. The header shows the node's IPs,
  datacenter, role and *LAN members*: how many Consul agents in the
  datacenter's LAN pool this node's agent sees alive.
  To switch to another node, click the node's name in the breadcrumb at
  the top, or press `/`: it lists the lab's nodes by datacenter and
  marks the ones that are degraded, down or starting. Type to filter,
  then press Enter or click a node to show its processes and logs.
- **Fake services**: on a node with a [fake service](fake-service.md#the-web-ui),
  send a request through it, break services down the chain for one
  request, and change its own faults.

## Making room

For more room for the topology, shrink or hide the panels beside it. The
button at the foot of the sidebar picks how the sidebar shows:

- **Pinned**: always open, with names (the default).
- **Icons only**: a narrow rail of icons. Each lab is a letter with its
  health dot; point at one for its name.
- **Auto-hide**: hidden. Point at the left edge of the window, or tap it,
  and the sidebar slides over the page; it slides away when you move off
  it or pick a page.

On the topology, the pin at the top of the **Details** panel switches it
between **Pinned** and **Auto-hide**. On auto-hide the diagram takes the
full width, and the panel slides in from the right when you pick a node
or point at the right edge. Click the diagram's background or press Esc
to put it away.

**Focus mode** shows the page alone, with no sidebar, header or details
panel: press `F`, or the topology's **Focus** button. Press `F` or Esc,
or **Exit**, to leave it.

| Key | Effect |
|---|---|
| `[` | Switch the sidebar: pinned, icons only, auto-hide. |
| `]` | Pin or auto-hide the topology's details panel. |
| `F` | Focus mode on or off. |
| `/` | On a node page, switch to another node. |

Each browser remembers the sidebar and details panel settings. Focus mode
lasts until you leave it or reload. On a narrow window the details panel
sits under the diagram and on a phone the sidebar is a bar across the
top, so these settings apply on wider windows only.

## Acting on the lab

From the UI you can restart, stop and start, pause and resume, kill and
partition nodes and heal the network ([faults](faults.md)), run the
lab's [scenarios](scenarios.md) and watch their steps, and take the lab
down. A lab with several scenarios gets a picker beside **Run scenario**;
a lab with none says so instead of offering the button. The [lab builder](lab-builder.md) writes and edits lab files.

## Open links

Nodes that serve a web UI get **Open** links: the Consul UI on each
server, the Vault UI on each [Vault server](vault.md), each
service's port, and what the [ingress and API gateways](gateways.md#open-links-on-gateways)
route to. The daemon proxies them from inside the
lab, so they work with a rootless or remote daemon too.

- With [TLS](acl-and-tls.md#tls), the Consul UI opens over HTTPS with
  the lab's CA. With ACLs, a *Copy token* button copies the management
  token to paste into its login.
- The Vault UI opens over HTTPS when its cluster has `tls: true`. Its
  *Copy token* button copies the cluster's root token, for the UI's
  Token login.
- Each app opens on an address of its own,
  `<node>-<port>--<lab>.parker.localhost`, which browsers send to your
  own machine. That keeps apps apart from each other and from Parker's
  UI. The link signs the browser in to that app only.

Because `*.localhost` always means the machine the browser runs on, open
links need the browser and `parker ui` on the same machine.

## Terminal

The terminal opens shells in the lab's nodes inside the UI, so you can
read and write config entries or `curl` a service without switching to
another window. Each is the shell `parker exec LAB NODE` gives you: root,
in the node's network, with its prompt, its history and the `consul`
CLI pointed at its agent.

![The terminal docked under a node page, with shells on three nodes in tabs](../assets/img/terminal-dark.webp)

- **Open a shell.** On a node page, or in the topology's node panel,
  click **Terminal**. If that node already has a tab, it takes you there;
  Shift-click opens another shell on it. **Copy command** copies
  `parker exec LAB NODE` for your own terminal.
- **Any node, from anywhere.** **+** in the panel lists the lab's nodes
  by datacenter. Type to filter, then press Enter (Shift+Enter for
  another shell on a node that has one).
- **One panel, every page.** The panel stays open as you move between
  the overview, the topology and node pages. Each shell is a tab; a dot
  on a tab means new output you haven't seen.
- **Dock, float, pop out, hide.** Docked, it sits under the page: drag
  its top edge to resize it. Floating, it sits over the page: drag its
  title to move it and its corner to resize it. Pop it out to its own
  window, or hide it to a bar while the shells keep running. The
  **Terminal** button in the top bar, or Ctrl+\`, shows and hides it. The
  browser remembers where you left it.
- **When a shell exits**, its tab keeps the output and offers a new
  shell on the same node.
- **On a phone** the panel opens full screen.

### Where it's on, and how long shells live

- **Where it's on.** `parker ui` always has it: the UI is yours, on your
  own machine, and gives no more than `parker exec` already does. The
  UI a daemon serves on `--listen` can be reached from other machines,
  so there it's off unless the daemon runs with `--terminal`; its
  **Terminal** buttons show a lock and say how to turn it on.
- **Signing in.** It uses the UI's own sign-in, and only answers pages
  from the UI itself.
- **Reloading the page.** A shell keeps running for 5 minutes with no
  page open. Reload, and the terminal reconnects to it with its recent
  output. Closing a shell's tab ends it, and so does stopping
  `parker ui`.
- **Limits.** A UI keeps up to 16 shells open at once.

The terminal is a convenience, not a sandbox. Anyone who can sign in to
the UI can run anything as root in the lab's nodes, so keep `parker ui`
on loopback and the daemon's token to yourself.

## The UI on a remote daemon

A daemon started with `--listen` also serves the UI itself, at
`https://HOST:PORT/`. Sign in with the token from
`parker daemon credentials`. See [remote use](remote.md#the-web-ui-on-the-daemon).
