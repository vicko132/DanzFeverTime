(() => {
  "use strict";

  const root = document.getElementById("fever");
  const background = document.getElementById("background");
  const frame = document.getElementById("frame");
  const mission = document.getElementById("mission");
  const timer = document.getElementById("timer");
  const sound = document.getElementById("sound");

  let lastInstance = "";
  let hideTimer = null;
  let countdownTimer = null;
  let pollBusy = false;

  function safePath(value) {
    if (typeof value !== "string") return "";
    return value.replace(/\\/g, "/");
  }

  function hide() {
    root.classList.remove("active");
    root.setAttribute("aria-hidden", "true");
    timer.textContent = "";
    if (hideTimer) clearTimeout(hideTimer);
    if (countdownTimer) clearInterval(countdownTimer);
    hideTimer = null;
    countdownTimer = null;
    try {
      sound.pause();
      sound.currentTime = 0;
    } catch (_) {}
  }

  function show(state) {
    const duration = Math.max(3000, Number(state.durationMilliseconds) || 15000);
    mission.textContent = String(state.missionText || "자유 포즈!");
    frame.src = safePath(state.framePath || "assets/frames/default-frame.png");
    background.style.backgroundImage =
      `url("${safePath(state.backgroundPath || "assets/backgrounds/default-background.png")}")`;

    const soundPath = safePath(state.soundPath || "");
    if (soundPath) {
      sound.src = soundPath;
      sound.volume = Math.max(0, Math.min(1, Number(state.soundVolume) || .75));
      sound.currentTime = 0;
      sound.play().catch(() => {});
    }

    root.classList.add("active");
    root.setAttribute("aria-hidden", "false");

    const startedAt = Date.now();
    const updateTimer = () => {
      const remaining = Math.max(0, duration - (Date.now() - startedAt));
      timer.textContent = `${Math.ceil(remaining / 1000)}초`;
    };
    updateTimer();
    countdownTimer = setInterval(updateTimer, 200);

    hideTimer = setTimeout(hide, duration);
  }

  function applyState(state) {
    if (!state || typeof state !== "object") return;
    if (!state.active) {
      if (lastInstance !== state.instanceId) {
        lastInstance = state.instanceId || lastInstance;
        hide();
      }
      return;
    }
    if (!state.instanceId || state.instanceId === lastInstance) return;
    lastInstance = state.instanceId;
    hide();
    show(state);
  }

  function poll() {
    if (pollBusy) return;
    pollBusy = true;
    const previous = window.DanzFeverState;
    const script = document.createElement("script");
    script.src = `state.js?t=${Date.now()}`;
    script.onload = () => {
      pollBusy = false;
      script.remove();
      if (window.DanzFeverState !== previous) {
        applyState(window.DanzFeverState);
      }
    };
    script.onerror = () => {
      pollBusy = false;
      script.remove();
    };
    document.head.appendChild(script);
  }

  applyState(window.DanzFeverState);
  setInterval(poll, 500);
})();
