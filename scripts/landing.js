(function () {
function updatePagerNav(prev, next, count, index, length) {
  prev.setAttribute("aria-disabled", String(index === 0));
  next.setAttribute("aria-disabled", String(index === length - 1));
  count.textContent = (index + 1) + " / " + length;
}

(function () {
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
      updatePagerNav(prev, next, counter, index, slides.length);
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
    gallery.querySelector(".x-shot-nav").hidden = false;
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
   screenshot placeholder out after the demo loads, and fits the dock to the panel.
   ===================================================================== */
(function () {
  var tabs = Array.prototype.slice.call(document.querySelectorAll(".x-tab"));
  const liveSwitch = document.getElementById("demo-live-switch");
  const liveState = liveSwitch?.querySelector(".x-demo-live__state");
  function updateLiveControl(panel) {
    if (liveSwitch) liveSwitch.hidden = !panel || typeof window.decodeDockDemo !== "function";
  }
  const demoFrames = new Map();
  // Only the six editable demo controls cross these sandboxed frames. No real API or storage.
  const sharedEdits = [{}, {}];
  let sharedAccount = 0, accountEpoch = 0;
  function sendSettings(frame, initial = false) {
    frame?.contentWindow?.postMessage({ type: "chzzk-demo-settings-state", account: sharedAccount,
      epoch: accountEpoch, edits: { ...sharedEdits[sharedAccount] }, initial }, "*");
  }
  window.addEventListener("message", event => {
    const kind = ["main", "mini"].find(k => event.source && event.source === demoFrames.get(k)?.contentWindow);
    const d = event.data;
    if (!kind || d?.type !== "chzzk-demo-settings-edit" || (d.account !== 0 && d.account !== 1)) return;
    if (d.key === "account") {
      if (kind !== "main") return;
      if (d.account !== sharedAccount) { sharedAccount = d.account; accountEpoch++; }
    } else {
      // Delayed mini clicks from a previous visit to an account must not overwrite this visit.
      if (d.account !== sharedAccount || (kind === "mini" && d.epoch !== accountEpoch)) {
        sendSettings(demoFrames.get(kind)); return;
      }
      if (d.key === "slowSec" ? ![0, 3, 5, 10, 30, 60, 120, 300].includes(d.value) :
          !["emojiOnly", "chat", "video", "mission", "subscription"].includes(d.key) || typeof d.value !== "boolean") return;
      sharedEdits[sharedAccount][d.key] = d.value;
    }
    ["main", "mini"].forEach(k => sendSettings(demoFrames.get(k)));
  });
  const fittedDocks = [
    { kind: "mini", box: document.querySelector(".x-dock--mini"), minWidth: 640, height: 120 },
    { kind: "stats", box: document.querySelector(".x-dock--stats"), minWidth: 760, height: 460 }
  ];
  function fitDocks() {
    for (const { kind, box, minWidth, height } of fittedDocks) {
      const frame = demoFrames.get(kind);
      if (!frame || !box?.clientWidth || !box.clientHeight) continue;
      const width = Math.max(minWidth, box.clientWidth);
      const scale = Math.min(1, box.clientWidth / width, box.clientHeight / height);
      frame.style.setProperty("--fit-width", width + "px");
      frame.style.setProperty("--fit-height", height + "px");
      frame.style.setProperty("--fit-scale", scale);
    }
  }
  if ("ResizeObserver" in window) {
    const observer = new ResizeObserver(fitDocks);
    fittedDocks.forEach(({ box }) => { if (box) observer.observe(box); });
  }
  window.addEventListener("resize", fitDocks);
  window.addEventListener("message", event => {
    const stats = demoFrames.get("stats");
    const eventData = event.data;
    if (!stats || event.source !== stats.contentWindow || eventData?.type !== "chzzk-demo-stats-height") return;
    if (!Number.isFinite(eventData.height) || eventData.height < 80 || eventData.height > 4000) return;
    fittedDocks[1].height = Math.ceil(eventData.height) + 2;
    fitDocks();
  });
  let demoLive = false;
  function syncLive(frame) {
    // srcdoc frames are sandboxed and have an opaque origin; send only the demo flag.
    frame.contentWindow?.postMessage({ type: "chzzk-demo-live", live: demoLive }, "*");
  }
  if (liveSwitch && typeof window.decodeDockDemo === "function") {
    liveSwitch.addEventListener("click", () => {
      demoLive = !demoLive;
      liveSwitch.setAttribute("aria-checked", String(demoLive));
      if (liveState) liveState.textContent = demoLive ? "ON" : "OFF";
      demoFrames.forEach(syncLive);
    });
  }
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
    demoFrames.set(box.dataset.dock, f);
    f.addEventListener("load", function () {
      syncLive(f);
      if (["main", "mini"].includes(box.dataset.dock)) sendSettings(f, true);
      box.classList.add("is-live");
    });
    box.appendChild(f);
    fitDocks();
  }

  function current() {
    var t = tabs.filter(function (x) { return x.getAttribute("aria-selected") === "true"; })[0];
    return t && document.getElementById(t.getAttribute("aria-controls"));
  }
  updateLiveControl(current());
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
      const pane = document.getElementById(t.getAttribute("aria-controls"));
      pane.hidden = !on;
      pane.inert = !on;
    });
    const panel = document.getElementById(tab.getAttribute("aria-controls"));
    updateLiveControl(panel);
    if (near) mount(panel);
  }
  function select(tab) {
    if (tab.getAttribute("aria-selected") === "true") return;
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


(function () {
  const stack = document.querySelector(".hero-stack");
  if (!stack) return;
  const toggle = stack.closest("figure")?.querySelector(".hero-stack__switch");
  const front = stack.querySelector(".hero-stack__card--in");
  const back = stack.querySelector(".hero-stack__card--out");
  if (!toggle || !front || !back) return;
  function show(signedIn) {
    stack.dataset.active = signedIn ? "signed-in" : "signed-out";
    front.setAttribute("aria-hidden", String(!signedIn));
    back.setAttribute("aria-hidden", String(signedIn));
    toggle.setAttribute("aria-checked", String(signedIn));
  }
  show(stack.dataset.active === "signed-in");
  toggle.hidden = false;
  toggle.addEventListener("click", () => show(stack.dataset.active !== "signed-in"));
})();


(function () {
  const deck = document.getElementById("content-deck");
  if (!deck) return;
  const viewport = deck.querySelector(".x-content-deck__window");
  const nav = deck.querySelector(".x-content-deck__nav");
  const buttons = Array.from(nav.querySelectorAll("[data-slide]"));
  const status = nav.querySelector('[role="status"]');
  const count = deck.querySelector(".x-content-deck__count");
  const scenes = Array.from(viewport.querySelectorAll(".x-content-deck__track > .x-sec"));
  const titles = scenes.map(scene => scene.querySelector("h2").textContent);
  let active = 0;

  function show(index) {
    const focusedControl = document.activeElement;
    const focusedPanel = scenes[active].contains(focusedControl);
    const changed = active !== index;
    active = index;
    scenes.forEach((scene, i) => {
      const offset = i - index;
      scene.dataset.slot = ["left-far", "left", "front", "right", "right-far"][offset + 2];
      scene.inert = i !== index;
    });
    buttons.forEach(button => {
      const delta = Number(button.dataset.slide);
      const target = scenes[index + delta];
      button.hidden = !target;
      if (target) {
        button.setAttribute("aria-label", titles[index + delta] + " 카드 보기");
        button.setAttribute("aria-controls", target.id);
      } else {
        button.removeAttribute("aria-controls");
      }
    });
    if (count) count.textContent = (index + 1) + " / " + scenes.length;
    status.textContent = titles[index] + " (" + (index + 1) + "/" + scenes.length + ")";
    const lostControl = buttons.some(button => button.hidden && button === focusedControl);
    if (changed && (focusedPanel || lostControl)) scenes[index].focus({ preventScroll: true });
  }
  function indexFor(hash) {
    const target = document.getElementById(hash.slice(1));
    return target ? scenes.findIndex(scene => scene.contains(target)) : -1;
  }
  function showHash(hash) {
    const index = indexFor(hash);
    if (index >= 0) show(index);
  }
  function step(delta) {
    const target = active + delta;
    if (target >= 0 && target < scenes.length) show(target);
  }

  nav.hidden = false;
  // A saved in-page section must not replace the first card on refresh.
  const reload = window.performance?.getEntriesByType("navigation")[0]?.type === "reload";
  show(reload ? 0 : Math.max(0, indexFor(location.hash)));
  deck.classList.add("is-ready");
  buttons.forEach(button => button.addEventListener("click", () => step(Number(button.dataset.slide))));
  document.querySelectorAll('a[href^="#"]').forEach(link => link.addEventListener("click", e => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const target = indexFor(link.hash);
    if (target < 0) return;
    if (link.hash === "#docks") {
      e.preventDefault();
      show(target);
      scenes[target].focus({ preventScroll: true });
      scenes[target].scrollIntoView({ block: "start" });
    } else show(target);
  }));
  window.addEventListener("hashchange", () => showHash(location.hash));
  deck.addEventListener("keydown", e => {
    if (!buttons.includes(e.target) && e.target !== scenes[active]) return;
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    e.preventDefault();
    step(e.key === "ArrowLeft" ? -1 : 1);
  });
  let touch;
  viewport.addEventListener("pointerdown", e => {
    touch = e.pointerType === "touch" && e.isPrimary && !e.target.closest(".x-feature-window, .x-shots, .x-scroll, button, a, input, select, summary")
      ? { id: e.pointerId, x: e.clientX, y: e.clientY } : null;
  });
  viewport.addEventListener("pointercancel", () => { touch = null; });
  viewport.addEventListener("pointerup", e => {
    if (!touch || e.pointerId !== touch.id) return;
    const dx = e.clientX - touch.x, dy = e.clientY - touch.y;
    touch = null;
    if (Math.abs(dx) >= 50 && Math.abs(dx) >= Math.abs(dy) * 1.4) step(dx < 0 ? 1 : -1);
  });
})();

document.querySelectorAll(".x-feature-group").forEach(section => {
  const viewport = section.querySelector(".x-feature-window");
  const track = section.querySelector(".x-bento");
  const nav = section.querySelector(".x-feature-nav");
  const tryLink = section.querySelector(".x-feature-try");
  const count = nav.querySelector(".x-shot-counter");
  const steps = Array.from(nav.querySelectorAll("[data-slide]"));
  const cards = Array.from(track.children);
  if (cards.length < 2 || steps.length !== 2 || !count) return;
  let active = 0;
  let touch, suppressClick = false;

  function showCard(index) {
    if (index < 0 || index >= cards.length) return;
    if (index !== active && cards[active].contains(document.activeElement)) viewport.focus({ preventScroll: true });
    active = index;
    track.style.transform = "translateX(" + (-100 * index / cards.length) + "%)";
    cards.forEach((card, i) => { card.inert = i !== index; });
    updatePagerNav(steps[0], steps[1], count, index, cards.length);
    if (tryLink) tryLink.hidden = index !== cards.length - 1;
  }

  track.style.setProperty("--feature-card-count", cards.length);
  section.classList.add("is-paged");
  viewport.tabIndex = 0;
  nav.hidden = false;
  showCard(0);
  steps.forEach(step => step.addEventListener("click", () => showCard(active + Number(step.dataset.slide))));
  function onArrow(event) {
    if (event.target !== viewport && !steps.includes(event.target)) return;
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    showCard(active + (event.key === "ArrowLeft" ? -1 : 1));
  }
  viewport.addEventListener("keydown", onArrow);
  nav.addEventListener("keydown", onArrow);
  viewport.addEventListener("pointerdown", event => {
    suppressClick = false;
    if (event.pointerType !== "touch" || !event.isPrimary || event.target.closest(".x-shots")) return;
    touch = { id: event.pointerId, x: event.clientX, y: event.clientY };
  });
  viewport.addEventListener("pointercancel", () => { touch = null; });
  viewport.addEventListener("pointerup", event => {
    if (!touch || touch.id !== event.pointerId) return;
    const dx = event.clientX - touch.x, dy = event.clientY - touch.y;
    touch = null;
    if (Math.abs(dx) < 48 || Math.abs(dx) < Math.abs(dy) * 1.3) return;
    suppressClick = true;
    showCard(active + (dx < 0 ? 1 : -1));
  });
  viewport.addEventListener("click", event => {
    if (!suppressClick || event.detail === 0) return;
    suppressClick = false;
    event.preventDefault();
    event.stopImmediatePropagation();
  }, true);
});

})();
