// Extras for the pages, which work without them: the "you were here" marker, the
// theme button, relative times, and copy buttons.
(function () {
  // Mark the story that was at the top on the last visit.
  try {
    var key = "firehose:" + location.pathname;
    var last = localStorage.getItem(key);
    var first = document.querySelector("article[id]");
    // If it still is, nothing is new and there is nothing to mark.
    if (last && first && last !== first.id) {
      var el = document.getElementById(last);
      if (el) {
        var m = document.createElement("div");
        m.className = "readmark";
        m.textContent = "\u00b7 \u00b7 \u00b7 you were here \u00b7 \u00b7 \u00b7";
        el.parentNode.insertBefore(m, el);
      }
    }
    if (first) localStorage.setItem(key, first.id);
  } catch (e) { /* no storage: no marker */ }

  // The theme button goes from auto to light to dark. The reader's choice wins
  // over the config's, which wins over the system's. A script in the page's head
  // applies it before anything is drawn.
  try {
    var KEY = "firehose:theme";
    var rootEl = document.documentElement;
    var toggles = document.querySelectorAll("button.themetoggle");
    function themeState() {
      try {
        var t = localStorage.getItem(KEY);
        if (t === "light" || t === "dark") return t;
      } catch (e) {}
      return "auto";
    }
    function themeGlyph(s) {
      return s === "light" ? "\u2600\ufe0e" : s === "dark" ? "\u263e" : "\u25d0";
    }
    function themeApply(s) {
      var attr = s === "auto" ? (rootEl.getAttribute("data-theme-default") || "") : s;
      if (attr) rootEl.setAttribute("data-theme", attr);
      else rootEl.removeAttribute("data-theme");
      try {
        if (s === "auto") localStorage.removeItem(KEY);
        else localStorage.setItem(KEY, s);
      } catch (e) {}
      for (var i = 0; i < toggles.length; i++) {
        toggles[i].textContent = themeGlyph(s);
        toggles[i].title = "Theme: " + s;
      }
    }
    for (var i = 0; i < toggles.length; i++) {
      toggles[i].textContent = themeGlyph(themeState());
      toggles[i].title = "Theme: " + themeState();
      toggles[i].addEventListener("click", function () {
        var order = ["auto", "light", "dark"];
        themeApply(order[(order.indexOf(themeState()) + 1) % order.length]);
      });
    }
  } catch (e) { /* cosmetic only */ }

  // Turn times from the last week into "3h ago". The page can't say that itself,
  // as it would soon be wrong. Hovering shows the full time.
  try {
    var times = document.querySelectorAll("time[datetime]");
    var now = Date.now();
    for (var i = 0; i < times.length; i++) {
      var t = times[i];
      var d = new Date(t.getAttribute("datetime"));
      if (isNaN(d.getTime())) continue;
      var s = Math.floor((now - d.getTime()) / 1000);
      if (s < 0) continue; // a date in the future: leave it
      var label = null;
      if (s < 60) label = "just now";
      else if (s < 3600) label = Math.floor(s / 60) + " min ago";
      else if (s < 86400) label = Math.floor(s / 3600) + "h ago";
      else if (s < 604800) label = Math.floor(s / 86400) + "d ago";
      if (label) {
        t.setAttribute("title", t.textContent);
        t.textContent = label;
      }
    }
  } catch (e) { /* cosmetic only */ }

  // Copy buttons. navigator.clipboard needs https or localhost; elsewhere, as on
  // a home network, copy from a hidden text box.
  function copyText(t) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(t);
    }
    return new Promise(function (resolve, reject) {
      var ta = document.createElement("textarea");
      ta.value = t;
      ta.setAttribute("readonly", "");
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      try {
        document.execCommand("copy") ? resolve() : reject(new Error("copy failed"));
      } catch (err) {
        reject(err);
      } finally {
        ta.remove();
      }
    });
  }

  document.addEventListener("click", function (e) {
    var b = e.target.closest("button.copy");
    if (!b) return;
    copyText(b.getAttribute("data-copy") || "").then(function () {
      var old = b.textContent;
      b.textContent = "\u2713";
      setTimeout(function () { b.textContent = old; }, 1200);
    });
  });
})();
