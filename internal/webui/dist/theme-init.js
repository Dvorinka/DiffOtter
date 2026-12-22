(() => {
  try {
    const saved = localStorage.getItem("diffotter-theme");
    const prefersDark = window.matchMedia("(prefers-color-scheme: dark)").matches;
    if (saved === "dark" || (!saved && prefersDark)) {
      document.documentElement.classList.add("dark");
    }
  } catch {
    // Ignore storage access errors in restricted browsing modes.
  }
})();
