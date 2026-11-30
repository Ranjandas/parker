"use strict";
// NodePick is the node finder: a popover that lists a lab's nodes by
// datacenter, filters as you type and picks with Enter or a click. The
// terminal's + uses it to open a shell, and the node page uses it to
// switch whose logs it shows.
const NodePick = (() => {
  const h = (s) => String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const dc = (n) => n.dc || "lab";
  const search = '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="7" cy="7" r="4.5"/><path d="M10.5 10.5l3 3"/></svg>';
  let cur = null; // { el, anchor, o }

  // role is what a row says under the name: leader or server, else the
  // node's processes other than its Consul agent.
  const role = (n) => n.role === "leader" ? "leader" : n.role === "follower" ? "server"
    : (n.processes || []).map((p) => p.name).filter((p) => p !== "consul").slice(0, 2).join(", ");

  // open shows the finder by anchor. o: lab, nodes, placeholder, empty
  // (shown with no lab), footer (HTML), note(n) (HTML at a row's end),
  // current (the node to start on), toggle (a selector for the buttons
  // that open and close it), onPick(name, event), onClose().
  function open(anchor, o) {
    close();
    const lab = o.lab || "";
    const nodes = o.nodes || [];
    const r = anchor.getBoundingClientRect();
    const d = document.createElement("div");
    d.className = "tpick";
    d.innerHTML = `<div class="q">${search}<input type="search" placeholder="${h(o.placeholder || (lab ? "Node in " + lab : "Open a lab first"))}" aria-label="Find a node" ${lab ? "" : "disabled"}></div><div class="rs" role="listbox"></div>
      ${o.footer ? `<div class="ft">${o.footer}</div>` : ""}`;
    document.body.appendChild(d);
    const w = d.offsetWidth || 340;
    d.style.left = Math.max(8, Math.min(r.left, innerWidth - w - 8)) + "px";
    if (r.top > innerHeight / 2) d.style.bottom = innerHeight - r.top + 8 + "px"; else d.style.top = r.bottom + 8 + "px";
    const inp = d.querySelector("input");
    let list = [];
    let hl = Math.max(0, sorted(nodes).findIndex((n) => n.name === o.current));
    const draw = () => {
      const q = inp.value.trim().toLowerCase();
      list = sorted(nodes).filter((n) => !q || (n.name + " " + dc(n) + " " + (n.role || "") + " " + role(n)).toLowerCase().includes(q));
      hl = Math.min(hl, Math.max(0, list.length - 1));
      let i = 0, last = null;
      d.querySelector(".rs").innerHTML = list.map((n) => {
        const head = dc(n) !== last ? `<h6>${h(dc(n))}</h6>` : "";
        last = dc(n);
        return head + `<div class="r ${i === hl ? "hl" : ""} ${n.name === o.current ? "cur" : ""}" role="option" data-i="${i++}"><b>${h(n.name)}</b><small>${h(role(n))}</small>${o.note ? o.note(n) || "" : ""}</div>`;
      }).join("") || `<div class="none">${lab ? "No node matches." : h(o.empty || "Pick a lab on the left first.")}</div>`;
      const on = d.querySelector(".r.hl");
      if (on && on.scrollIntoView) on.scrollIntoView({ block: "nearest" });
    };
    const choose = (n, e) => { close(); o.onPick(n.name, e); };
    inp.addEventListener("input", () => { hl = 0; draw(); });
    inp.addEventListener("keydown", (e) => {
      if (e.key === "ArrowDown") { hl = Math.min(hl + 1, list.length - 1); draw(); e.preventDefault(); }
      else if (e.key === "ArrowUp") { hl = Math.max(hl - 1, 0); draw(); e.preventDefault(); }
      else if (e.key === "Enter" && list[hl]) { e.preventDefault(); choose(list[hl], e); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); close(); }
    });
    d.addEventListener("click", (e) => {
      const row = e.target.closest(".r[data-i]");
      if (row && list[+row.dataset.i]) { e.preventDefault(); choose(list[+row.dataset.i], e); }
    });
    cur = { el: d, anchor, o };
    draw();
    inp.focus();
  }

  // sorted keeps each datacenter's nodes together, in the order given.
  function sorted(nodes) {
    const dcs = [...new Set(nodes.map(dc))].sort();
    return dcs.flatMap((x) => nodes.filter((n) => dc(n) === x));
  }

  function close() {
    if (!cur) return;
    const c = cur;
    cur = null;
    c.el.remove();
    if (c.o.onClose) c.o.onClose();
  }

  // A click outside the finder, other than on a button that toggles it,
  // closes it.
  addEventListener("click", (e) => {
    if (!cur || cur.el.contains(e.target)) return;
    if (cur.anchor.contains(e.target) || (cur.o.toggle && e.target.closest && e.target.closest(cur.o.toggle))) return;
    close();
  }, true);

  return { open, close, isOpen: () => !!cur, anchor: () => cur && cur.anchor };
})();
