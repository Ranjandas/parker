// Sidebar modes. The left sidebar is pinned, icons only, or auto-hide; the
// topology's details panel is pinned or auto-hide. Each browser remembers
// its choice (theme.js applies it before the page paints). The modes live
// on <html> as data-side / data-insp and the slid-in state as the
// side-peek / insp-peek classes, so views can re-render freely.
const PANES = (() => {
  const SIDE = ["pinned", "icons", "auto"];
  const root = document.documentElement;
  const get = (k, all, def) => { try { const v = localStorage.getItem(k); return all.includes(v) ? v : def; } catch (e) { return def; } };
  const put = (k, v) => { try { localStorage.setItem(k, v); } catch (e) { /* storage blocked: this page only */ } };
  root.dataset.side = get("parker-sidebar", SIDE, "pinned");
  root.dataset.insp = get("parker-details", ["pinned", "auto"], "pinned");

  const ICONS = {
    pinned: '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="1.5" y="2.5" width="13" height="11" rx="2"/><path d="M6.5 2.5v11" /><path d="M3.3 5.5h1.6M3.3 8h1.6M3.3 10.5h1.6" stroke-width="1.3"/></svg>',
    icons: '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="1.5" y="2.5" width="13" height="11" rx="2"/><path d="M4.5 2.5v11"/><circle cx="3" cy="6" r=".5" fill="currentColor"/><circle cx="3" cy="10" r=".5" fill="currentColor"/></svg>',
    auto: '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="1.5" y="2.5" width="13" height="11" rx="2"/><path d="M4.5 2.5v11" stroke-dasharray="1.6 1.6"/><path d="M8 6l2 2-2 2"/></svg>',
    pin: '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"><path d="M10 1.8l4.2 4.2-2.2.8-2.6 2.6.3 3.3-1.2 1.2L5.8 11 2.5 14.3M5.8 11L2.9 8.1l1.2-1.2 3.3.3L10 4.6z"/></svg>',
    unpin: '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"><path d="M10 1.8l4.2 4.2-2.2.8-2.6 2.6.3 3.3-1.2 1.2L5.8 11 2.5 14.3M5.8 11L2.9 8.1l1.2-1.2 3.3.3L10 4.6z"/><path d="M1.8 1.8l12.4 12.4"/></svg>',
  };
  const LABEL = { pinned: "Pinned", icons: "Icons only", auto: "Auto-hide" };
  const HINT = {
    pinned: "Always open, with names.",
    icons: "A narrow rail of icons.",
    auto: "Hidden; point at the left edge to open it.",
  };

  // The page around the panes changed size: refit the diagram and terminal.
  const relayout = () => {
    dispatchEvent(new Event("resize"));
    setTimeout(() => dispatchEvent(new Event("resize")), 220);
  };

  function setSide(m) {
    if (!SIDE.includes(m) || root.dataset.side === m) return;
    root.dataset.side = m;
    root.classList.remove("side-peek");
    put("parker-sidebar", m);
    closeMenu();
    relayout();
  }
  function setInsp(m) {
    if (root.dataset.insp === m) return;
    root.dataset.insp = m;
    root.classList.remove("insp-peek");
    put("parker-details", m);
    const b = document.querySelector(".tsh .pinb");
    if (b) b.outerHTML = pinButton();
    relayout();
  }

  // ---------- focus mode ----------
  // F shows the view alone; F or Esc brings the panes back. Not remembered.
  function setFocus(on) {
    if (root.classList.contains("focus") === on) return;
    root.classList.toggle("focus", on);
    root.classList.remove("side-peek", "insp-peek");
    closeMenu();
    let bar = document.querySelector(".focusbar");
    if (on && !bar) {
      bar = document.createElement("div");
      bar.className = "focusbar";
      bar.innerHTML = '<span><b>Focus mode</b> · <kbd>F</kbd> or <kbd>Esc</kbd> to leave</span><button class="btn sm" data-focus="off">Exit</button>';
      document.body.appendChild(bar);
    }
    relayout();
  }

  // ---------- the sidebar's mode menu ----------
  let menu = null;
  function openMenu(btn) {
    closeMenu();
    const cur = root.dataset.side;
    menu = document.createElement("div");
    menu.className = "smenu";
    menu.setAttribute("role", "menu");
    menu.innerHTML = `<h6>Sidebar</h6>${SIDE.map((m) => `<button role="menuitemradio" aria-checked="${m === cur}" data-smode="${m}">${ICONS[m]}<b>${LABEL[m]}</b><span class="ck">✓</span><small>${HINT[m]}</small></button>`).join("")}
      <div class="ft"><kbd>[</kbd> switches the sidebar, <kbd>]</kbd> the topology's details panel, <kbd>F</kbd> focus mode.</div>`;
    document.body.appendChild(menu);
    const r = btn.getBoundingClientRect();
    menu.style.left = Math.max(8, Math.min(r.left, innerWidth - menu.offsetWidth - 8)) + "px";
    menu.style.top = Math.max(8, r.top - menu.offsetHeight - 8) + "px";
    btn.setAttribute("aria-expanded", "true");
    const on = menu.querySelector('[aria-checked="true"]');
    if (on) on.focus();
  }
  function closeMenu() {
    if (!menu) return;
    menu.remove();
    menu = null;
    const b = document.querySelector(".smode");
    if (b) b.setAttribute("aria-expanded", "false");
  }

  // ---------- sliding in and out ----------
  // A mouse opens a hidden pane by pointing at its edge and closes it by
  // leaving; a tap on the edge opens it and a tap elsewhere closes it.
  const timers = {};
  const peek = (cls, on) => { clearTimeout(timers[cls]); root.classList.toggle(cls, on); };
  const later = (cls) => { clearTimeout(timers[cls]); timers[cls] = setTimeout(() => root.classList.remove(cls), 350); };
  const LEFT = ".side,.sedge,.smenu", RIGHT = ".tside,.tedge";
  const isHover = (e) => e.pointerType !== "touch";
  document.addEventListener("pointerover", (e) => {
    if (!isHover(e) || !e.target.closest) return;
    if (root.dataset.side === "auto" && e.target.closest(LEFT)) peek("side-peek", true);
    if (root.dataset.insp === "auto" && e.target.closest(RIGHT)) peek("insp-peek", true);
  });
  document.addEventListener("pointerout", (e) => {
    if (!isHover(e) || !e.target.closest) return;
    const to = e.relatedTarget && e.relatedTarget.closest ? e.relatedTarget : null;
    if (e.target.closest(LEFT) && !(to && to.closest(LEFT)) && !menu) later("side-peek");
    if (e.target.closest(RIGHT) && !(to && to.closest(RIGHT))) later("insp-peek");
  });
  document.addEventListener("click", (e) => {
    const t = e.target;
    const fb = t.closest("[data-focus]");
    if (fb) { e.preventDefault(); setFocus(fb.dataset.focus === "on"); return; }
    const sm = t.closest(".smode");
    if (sm) { e.preventDefault(); if (menu) closeMenu(); else openMenu(sm); return; }
    const mi = t.closest("[data-smode]");
    if (mi) { setSide(mi.dataset.smode); return; }
    if (t.closest(".tsh .pinb")) { setInsp(root.dataset.insp === "auto" ? "pinned" : "auto"); return; }
    if (menu && !t.closest(".smenu")) closeMenu();
    if (t.closest(".sedge")) { peek("side-peek", !root.classList.contains("side-peek")); return; }
    if (t.closest(".tedge")) { peek("insp-peek", true); return; }
    // Following a link in the slid-in sidebar, or clicking past it, closes it.
    if (root.classList.contains("side-peek") && (!t.closest(".side") || t.closest(".side a[href]"))) peek("side-peek", false);
  }, true);
  // Picking a node opens the details panel; pressing on the diagram's
  // background closes it.
  document.addEventListener("pointerdown", (e) => {
    const st = e.target.closest && e.target.closest("#stage");
    if (!st || root.dataset.insp !== "auto") return;
    if (e.target.closest(".nd,.globe")) peek("insp-peek", true);
    else if (!e.target.closest(".tools,.zoom,.legend")) peek("insp-peek", false);
  });
  addEventListener("hashchange", () => { root.classList.remove("insp-peek", "side-peek"); closeMenu(); });
  const typing = (t) => t && (t.closest("input,textarea,select,[contenteditable],.xterm,dialog[open]"));
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      if (menu) { closeMenu(); e.stopPropagation(); return; }
      if (root.classList.contains("side-peek") || root.classList.contains("insp-peek")) { root.classList.remove("side-peek", "insp-peek"); return; }
      if (root.classList.contains("focus") && !typing(e.target)) setFocus(false);
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey || typing(e.target) || innerWidth <= 760) return;
    if (e.key === "f" || e.key === "F") {
      setFocus(!root.classList.contains("focus"));
    } else if (e.key === "[") {
      const m = SIDE[(SIDE.indexOf(root.dataset.side) + 1) % SIDE.length];
      setSide(m);
      if (typeof toast === "function") toast("Sidebar: " + LABEL[m].toLowerCase());
    } else if (e.key === "]" && document.querySelector(".tsh") && innerWidth > 1180) {
      setInsp(root.dataset.insp === "auto" ? "pinned" : "auto");
      if (typeof toast === "function") toast(root.dataset.insp === "auto" ? "Details panel: auto-hide" : "Details panel: pinned");
    }
  });

  function pinButton() {
    const auto = root.dataset.insp === "auto";
    return `<button class="pinb ${auto ? "" : "on"}" aria-pressed="${!auto}" title="${auto ? "Pin the details panel open" : "Auto-hide the details panel: it slides in when you pick a node or point at the right edge"} (])">${auto ? ICONS.unpin : ICONS.pin}${auto ? "Auto-hide" : "Pinned"}</button>`;
  }

  return {
    // The sidebar's mode button, for its footer.
    modeButton: () => `<button class="smode" aria-haspopup="menu" aria-expanded="false" title="Sidebar: pinned, icons only or auto-hide ([)" aria-label="Sidebar mode">${ICONS.icons}</button>`,
    // The details panel's header, with its pin.
    inspHeader: () => `<div class="tsh"><h4>Details</h4><div class="grow"></div>${pinButton()}</div>`,
    // The topology's button into focus mode.
    focusButton: () => '<button class="btn sm focusb" data-focus="on" title="Show the diagram alone (F)">Focus <kbd>F</kbd></button>',
    // Pick a node with the panel on auto-hide: slide it in.
    showInsp: () => { if (root.dataset.insp === "auto") peek("insp-peek", true); },
  };
})();
