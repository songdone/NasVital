(function () {
  try {
    var p = localStorage.getItem("eg-palette");
    if (p !== "gold" && p !== "mint") p = "gold";
    var mp = localStorage.getItem("eg-mode-pref");
    if (mp !== "dark" && mp !== "light" && mp !== "auto") mp = "auto";
    var resolved = mp === "auto"
      ? (window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")
      : mp;
    document.documentElement.setAttribute("data-palette", p);
    document.documentElement.setAttribute("data-mode", resolved);
  } catch (e) {}
})();
