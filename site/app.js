(() => {
  const root = document.documentElement;
  const meta = document.querySelector('meta[name="theme-color"]');
  const btn = document.querySelector("[data-theme-toggle]");
  const key = "inform-theme";

  function apply(theme) {
    const dark = theme === "dark";
    root.classList.toggle("dark", dark);
    if (meta) meta.content = dark ? "#eae8e6" : "#2c2826";
    if (btn) btn.setAttribute("aria-pressed", String(dark));
  }

  apply(root.classList.contains("dark") ? "dark" : "light");

  btn?.addEventListener("click", () => {
    const next = root.classList.contains("dark") ? "light" : "dark";
    try {
      localStorage.setItem(key, next);
    } catch (e) {}
    apply(next);
  });

  const stored = (() => {
    try {
      return localStorage.getItem(key);
    } catch (e) {
      return null;
    }
  })();

  if (!stored && window.matchMedia) {
    matchMedia("(prefers-color-scheme: dark)").addEventListener("change", (event) => {
      if (localStorage.getItem(key)) return;
      apply(event.matches ? "dark" : "light");
    });
  }
})();
