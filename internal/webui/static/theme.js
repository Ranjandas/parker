// Applies the saved theme before the page paints.
try {
  const t = localStorage.getItem("parker-theme");
  if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
} catch (e) { /* storage blocked: follow the system */ }
// And the sidebar modes (panes.js), so the layout doesn't jump on load.
try {
  const sd = localStorage.getItem("parker-sidebar"), dt = localStorage.getItem("parker-details");
  if (sd === "icons" || sd === "auto") document.documentElement.dataset.side = sd;
  if (dt === "auto") document.documentElement.dataset.insp = dt;
} catch (e) { /* storage blocked: pinned */ }
