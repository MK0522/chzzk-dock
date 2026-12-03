(function () {
  if ("IntersectionObserver" in window && !matchMedia("(prefers-reduced-motion: reduce)").matches) {
    const observer = new IntersectionObserver((entries) => {
      entries.forEach(({ target, isIntersecting }) => {
        if (!isIntersecting) return;
        target.classList.add("is-entering");
        observer.unobserve(target);
      });
    }, { threshold: 0.12 });
    document.querySelectorAll(".x-sec").forEach((section) => observer.observe(section));
  }

  document.querySelectorAll(".x-shots").forEach((gallery) => {
    const slides = Array.from(gallery.querySelectorAll(".x-shot-track figure"));
    const prev = gallery.querySelector('[data-slide="-1"]');
    const next = gallery.querySelector('[data-slide="1"]');
    const counter = gallery.querySelector(".x-shot-counter");
    const dotsWrap = document.createElement("div");
    dotsWrap.className = "x-shot-dots";
    const dots = slides.map((_, i) => {
      const dot = document.createElement("button");
      dot.type = "button";
      dot.className = "x-shot-dot";
      dot.setAttribute("aria-label", (i + 1) + "번 화면 보기");
      dot.addEventListener("click", () => {
        index = i;
        showSlide();
      });
      dotsWrap.appendChild(dot);
      return dot;
    });
    counter.parentNode.insertBefore(dotsWrap, counter);
    let index = 0;
    function showSlide() {
      slides.forEach((slide, i) => { slide.hidden = i !== index; });
      dots.forEach((dot, i) => {
        const active = i === index;
        dot.classList.toggle("is-active", active);
        dot.setAttribute("aria-pressed", String(active));
      });
      prev.setAttribute("aria-disabled", String(index === 0));
      next.setAttribute("aria-disabled", String(index === slides.length - 1));
      counter.textContent = (index + 1) + " / " + slides.length;
    }
    function move(delta) {
      const target = index + delta;
      if (target < 0 || target >= slides.length) return;
      const focusOnImage = slides[index].contains(document.activeElement);
      index = target;
      showSlide();
      if (focusOnImage) slides[index].querySelector("a").focus({ preventScroll: true });
    }
    prev.addEventListener("click", () => move(-1));
    next.addEventListener("click", () => move(1));
    gallery.addEventListener("keydown", (event) => {
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
      event.preventDefault();
      move(event.key === "ArrowLeft" ? -1 : 1);
    });
    prev.hidden = next.hidden = counter.hidden = false;
    showSlide();
  });

  const photo = document.getElementById("photo-zoom");
  const photoImg = photo.querySelector("img");
  document.querySelectorAll("[data-zoom]").forEach((link) => {
    link.addEventListener("click", (event) => {
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || !photo.showModal) return;
      event.preventDefault();
      const label = link.querySelector("img").alt;
      photoImg.src = link.href;
      photoImg.alt = label;
      document.getElementById("photo-zoom-title").textContent = label;
      photo.showModal();
      photoImg.parentElement.scrollTop = 0;
    });
  });
  photo.addEventListener("click", (event) => {
    if (event.target === photo) photo.close();
  });

  const progress = document.getElementById("page-progress");
  const railLinks = Array.from(document.querySelectorAll(".x-rail a"));
  const railSections = railLinks.map((link) => document.querySelector(link.hash));
  let activeLocation = 0;
  let frame = 0;
  function updateProgress() {
    frame = 0;
    const root = document.scrollingElement;
    const length = root.scrollHeight - root.clientHeight;
    progress.value = length > 0 ? Math.max(0, Math.min(1, root.scrollTop / length)) : 1;
    const readingLine = Math.min(240, root.clientHeight * 0.35);
    const last = railSections.length - 1;
    let locationIndex = 0;
    for (let i = 1; i <= last; i++) {
      if (railSections[i].getBoundingClientRect().top <= readingLine) locationIndex = i;
    }
    if (length > 0 && root.scrollTop >= length - 2) locationIndex = last;
    if (locationIndex !== activeLocation) {
      railLinks[activeLocation].removeAttribute("aria-current");
      railLinks[locationIndex].setAttribute("aria-current", "location");
      activeLocation = locationIndex;
    }
  }
  function scheduleProgress() {
    if (!frame) frame = requestAnimationFrame(updateProgress);
  }
  window.addEventListener("scroll", scheduleProgress, { passive: true });
  window.addEventListener("resize", scheduleProgress);
  if ("ResizeObserver" in window) new ResizeObserver(scheduleProgress).observe(document.body);
  scheduleProgress();

  const versionLabels = document.querySelectorAll("[data-release-version]");
  fetch("https://api.github.com/repos/MK0522/chzzk-dock/releases/latest", { credentials: "omit" })
    .then((response) => {
      if (!response.ok) throw new Error("Release lookup failed");
      return response.json();
    })
    .then((release) => {
      if (release.prerelease === false && release.draft === false && typeof release.tag_name === "string" && release.tag_name) {
        versionLabels.forEach((label) => { label.textContent = "최신 안정판 " + release.tag_name; });
      }
    })
    .catch(() => {});
})();

/* =====================================================================
   DEMO TABS: switches the 01 panels, mounts each live demo (decoded from
   dock-demos.js into a sandboxed srcdoc iframe) once the section is near, fades the
   screenshot placeholder out after the demo loads, and shows the sideways-scroll hint
   only when a demo is wider than its column. No copy lives here.
   ===================================================================== */
(function () {
  var tabs = Array.prototype.slice.call(document.querySelectorAll(".x-tab"));
  var reduce = window.matchMedia("(prefers-reduced-motion: reduce)");
  var near = false;
  function mount(panel) {
    var box = panel && panel.querySelector(".x-dock");
    if (!box || box.dataset.mounted || typeof window.decodeDockDemo !== "function") return;
    box.dataset.mounted = "1";
    var f = document.createElement("iframe");
    f.setAttribute("sandbox", "allow-scripts");
    f.setAttribute("title", box.dataset.title);
    try { f.srcdoc = window.decodeDockDemo(box.dataset.dock); } catch (e) { box.dataset.mounted = ""; return; }
    // srcdoc is set before insertion, so the only load event is the demo's own (not about:blank).
    f.addEventListener("load", function () {
      setTimeout(function () { box.classList.add("is-live"); }, 250);
    }, { once: true });
    box.appendChild(f);
  }

  var scrolls = Array.prototype.slice.call(document.querySelectorAll(".x-scroll"));
  function hints() {
    scrolls.forEach(function (s) {
      var h = s.previousElementSibling;
      // offsetWidth ignores the reveal's scale(0.97), so the hint never flickers mid-animation
      var d = s.firstElementChild, w = Math.max(s.scrollWidth, d ? d.offsetWidth : 0);
      if (h && h.classList.contains("x-scroll__hint")) h.hidden = !s.clientWidth || w <= s.clientWidth + 1;
    });
  }
  if ("ResizeObserver" in window) {
    var ro = new ResizeObserver(hints);
    scrolls.forEach(function (s) { ro.observe(s); });
  }
  window.addEventListener("resize", hints);
  hints();
  function current() {
    var t = tabs.filter(function (x) { return x.getAttribute("aria-selected") === "true"; })[0];
    return t && document.getElementById(t.getAttribute("aria-controls"));
  }
  var sec = document.getElementById("docks");
  if ("IntersectionObserver" in window) {
    var io = new IntersectionObserver(function (es) {
      if (es.some(function (e) { return e.isIntersecting; })) { near = true; io.disconnect(); mount(current()); }
    }, { rootMargin: "400px 0px" });
    io.observe(sec);
  } else { near = true; mount(current()); }

  function show(tab) {
    tabs.forEach(function (t) {
      var on = t === tab;
      t.setAttribute("aria-selected", on ? "true" : "false");
      t.tabIndex = on ? 0 : -1;
      document.getElementById(t.getAttribute("aria-controls")).hidden = !on;
    });
    if (near) mount(document.getElementById(tab.getAttribute("aria-controls")));
    hints();
  }
  function select(tab) {
    if (tab.getAttribute("aria-selected") === "true") {
      var panel = document.getElementById(tab.getAttribute("aria-controls"));
      panel.scrollIntoView({ behavior: reduce.matches ? "auto" : "smooth", block: "nearest" });
      panel.focus({ preventScroll: true });
      panel.classList.remove("is-pinged");
      void panel.offsetWidth;
      panel.classList.add("is-pinged");
      clearTimeout(panel._ping);
      panel._ping = setTimeout(function () { panel.classList.remove("is-pinged"); }, 900);
      return;
    }
    show(tab);
  }
  tabs.forEach(function (t, i) {
    t.addEventListener("click", function () { select(t); });
    t.addEventListener("keydown", function (e) {
      var n = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
      if (!n) return;
      e.preventDefault();
      var next = tabs[(i + n + tabs.length) % tabs.length];
      next.focus();
      select(next);
    });
  });
})();
