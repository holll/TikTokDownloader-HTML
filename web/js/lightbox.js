(function () {
  "use strict";

  /* ── State ──────────────────────────────────────────────────── */
  let lbScale = 1, lbX = 0, lbY = 0;
  let isDragging = false;
  let dragStartX = 0, dragStartY = 0;
  let dragOriginX = 0, dragOriginY = 0;
  let dragMoved = false;
  let lastPinchDist = 0;
  let swipeStart = null;
  let pinching = false;
  let lbGroup = [], lbIndex = 0;
  let $opener = null;
  let lbBodyOverflow = "";

  /* ── Cached DOM references ──────────────────────────────────── */
  let $lightbox, $content, $counter, $prev, $next, $inner, $close;

  /* 将各页面里相同的 div.lightbox 一次性升级为原生 dialog */
  function convertToNativeDialog() {
    const el = document.getElementById("lightbox");
    if (!el || el.tagName === "DIALOG") return el;
    if (typeof HTMLDialogElement === "undefined" ||
        typeof HTMLDialogElement.prototype.showModal !== "function") {
      el.setAttribute("role", "dialog");
      el.setAttribute("aria-modal", "true");
      if (!el.hasAttribute("aria-label")) el.setAttribute("aria-label", "媒体预览");
      return el;
    }
    const dialog = document.createElement("dialog");
    dialog.id = el.id || "lightbox";
    dialog.className = el.className;
    dialog.setAttribute("aria-label", el.getAttribute("aria-label") || "媒体预览");
    while (el.firstChild) dialog.appendChild(el.firstChild);
    if (el.parentNode) el.parentNode.replaceChild(dialog, el);
    return dialog;
  }

  function cacheDom() {
    $lightbox = convertToNativeDialog();
    if (!$lightbox) return;
    if ($lightbox.tagName === "DIALOG" && !$lightbox.hasAttribute("aria-label")) {
      $lightbox.setAttribute("aria-label", "媒体预览");
    }
    if ($lightbox.tagName !== "DIALOG") {
      $lightbox.setAttribute("role", "dialog");
      $lightbox.setAttribute("aria-modal", "true");
      if (!$lightbox.hasAttribute("tabindex")) $lightbox.setAttribute("tabindex", "-1");
    }
    $content  = document.getElementById("lightbox-content");
    $counter  = document.getElementById("lb-counter");
    $prev     = document.getElementById("lb-prev");
    $next     = document.getElementById("lb-next");
    $inner    = document.getElementById("lightbox-inner");
    $close    = $lightbox.querySelector(".lightbox-close");
    if ($close && !$close.hasAttribute("aria-label")) {
      $close.setAttribute("aria-label", "关闭预览");
    }
    if ($prev && !$prev.hasAttribute("aria-label")) {
      $prev.setAttribute("aria-label", "上一张");
    }
    if ($next && !$next.hasAttribute("aria-label")) {
      $next.setAttribute("aria-label", "下一张");
    }
  }

  function usesNativeDialog() {
    return !!$lightbox && $lightbox.tagName === "DIALOG" &&
      typeof $lightbox.showModal === "function";
  }

  function isLightboxOpen() {
    if (!$lightbox) return false;
    return usesNativeDialog()
      ? $lightbox.open
      : $lightbox.classList.contains("active");
  }

  /* ── Transform ───────────────────────────────────────────────── */
  function applyTransform() {
    const img = $content && $content.querySelector("img");
    if (img) {
      img.style.transform =
        "translate(" + lbX + "px," + lbY + "px) scale(" + lbScale + ")";
    }
  }

  /* ── Helpers ─────────────────────────────────────────────────── */
  function isImageItem() {
    return lbGroup[lbIndex] && lbGroup[lbIndex].type === "image";
  }

  function releaseMedia() {
    if (!$content) return;
    const oldVideo = $content.querySelector("video");
    if (oldVideo) {
      oldVideo.pause();
      oldVideo.removeAttribute("src");
      try { oldVideo.load(); } catch (e) {}
    }
    const oldImg = $content.querySelector("img");
    if (oldImg) oldImg.removeAttribute("src");
    $content.replaceChildren();
  }

  /* ── Show item ───────────────────────────────────────────────── */
  function lbShowImage(idx) {
    const item = lbGroup[idx];
    if (!item || !$content) return;

    const direction = idx > lbIndex ? 1 : idx < lbIndex ? -1 : 0;
    releaseMedia();
    lbIndex = idx;
    lbScale = 1; lbX = 0; lbY = 0;
    $inner.classList.toggle("image-gesture", isImageItem());
    const hint = $lightbox.querySelector(".lightbox-zoom-hint");
    if (hint) hint.hidden = !isImageItem();

    if (item.type === "video") {
      const video = document.createElement("video");
      video.controls = true;
      video.playsInline = true;
      video.setAttribute("playsinline", "");
      video.setAttribute("webkit-playsinline", "");
      video.setAttribute("preload", "metadata");
      video.setAttribute("aria-label", "视频预览");
      const status = document.createElement("div");
      status.className = "lightbox-media-status";
      status.setAttribute("role", "status");
      status.setAttribute("aria-live", "polite");
      status.textContent = "正在加载视频…";
      if (window.MediaRuntime) {
        MediaRuntime.bindStatus(video, status, function () {});
      }
      video.src = item.src || "";
      $content.appendChild(video);
      $content.appendChild(status);
    } else {
      const img = document.createElement("img");
      img.alt = "媒体图片 " + (idx + 1);
      img.draggable = false;
      img.src = item.src || "";
      $content.appendChild(img);
    }

    if ($counter) {
      $counter.textContent = lbGroup.length > 1
        ? (idx + 1) + " / " + lbGroup.length
        : "";
    }
    if ($prev) {
      $prev.disabled = (idx === 0);
      $prev.style.display = lbGroup.length > 1 ? "flex" : "none";
    }
    if ($next) {
      $next.disabled = (idx === lbGroup.length - 1);
      $next.style.display = lbGroup.length > 1 ? "flex" : "none";
    }
    if (direction && $content) {
      $content.classList.remove("lightbox-enter-next", "lightbox-enter-prev");
      void $content.offsetWidth;
      $content.classList.add(direction > 0 ? "lightbox-enter-next" : "lightbox-enter-prev");
      $content.addEventListener("animationend", function onAnimationEnd() {
        $content.classList.remove("lightbox-enter-next", "lightbox-enter-prev");
        $content.removeEventListener("animationend", onAnimationEnd);
      });
    }
  }

  /* ── Navigation ──────────────────────────────────────────────── */
  function lbNavigate(dir) {
    const next = lbIndex + dir;
    if (next >= 0 && next < lbGroup.length) lbShowImage(next);
  }

  /* ── Open / Close ────────────────────────────────────────────── */
  function cleanupLightbox() {
    releaseMedia();
    if ($inner) $inner.classList.remove("dragging");
    if ($lightbox) $lightbox.classList.remove("active");
    if ($lightbox && $lightbox.tagName !== "DIALOG") {
      document.body.style.overflow = lbBodyOverflow;
    }
    lbScale = 1; lbX = 0; lbY = 0;
    lbGroup = []; lbIndex = 0;
    isDragging = false;
    lastPinchDist = 0;
    swipeStart = null;
    pinching = false;
  }

  window.lbOpen = function (el) {
    if (!el || !el.dataset.group) return;
    try {
      lbGroup = JSON.parse(el.dataset.group);
    } catch (e) {
      return;
    }
    if (!lbGroup.length) return;

    cacheDom();
    if (!$lightbox || !$content) return;
    $opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    isDragging = false;
    dragMoved = false;

    const wasOpen = isLightboxOpen();
    if (usesNativeDialog()) {
      if (!$lightbox.open) $lightbox.showModal();
    } else {
      if (!wasOpen) lbBodyOverflow = document.body.style.overflow;
      $lightbox.classList.add("active");
      if ($lightbox.tagName === "DIALOG") {
        $lightbox.setAttribute("open", "");
      } else {
        document.body.style.overflow = "hidden";
      }
    }
    lbShowImage(parseInt(el.dataset.idx, 10) || 0);
    if (!usesNativeDialog()) {
      try { ($close || $lightbox).focus({ preventScroll: true }); }
      catch (e) { try { ($close || $lightbox).focus(); } catch (ignored) {} }
    }
  };

  function restoreFocus() {
    if ($opener && $opener.isConnected) {
      try { $opener.focus({ preventScroll: true }); } catch (e) { try { $opener.focus(); } catch (ignored) {} }
    }
    $opener = null;
  }

  function closeLightbox() {
    if (!$lightbox) return;
    cleanupLightbox();
    if ($lightbox.open) {
      if (typeof $lightbox.close === "function") {
        $lightbox.close();
      } else {
        $lightbox.removeAttribute("open");
      }
    }
    $lightbox.classList.remove("active");
    restoreFocus();
  }

  /* ── Event listeners ─────────────────────────────────────────── */

  cacheDom();

  /* Click-outside-to-close */
  $lightbox.addEventListener("click", function (e) {
    if (e.target === this) closeLightbox();
  });

  function fallbackFocusableElements() {
    if (!$lightbox) return [];
    const nodes = $lightbox.querySelectorAll(
      'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
    );
    return Array.prototype.filter.call(nodes, function (node) {
      return node.getClientRects().length > 0 && node.getAttribute('aria-hidden') !== 'true';
    });
  }

  /* Keyboard: Esc 由原生 modal dialog 处理；fallback 需要自行 trap focus */
  document.addEventListener("keydown", function (e) {
    if (!isLightboxOpen()) return;
    if (e.key === "Escape") {
      if (!usesNativeDialog()) closeLightbox();
    } else if (e.key === "ArrowLeft") {
      lbNavigate(-1);
    } else if (e.key === "ArrowRight") {
      lbNavigate(1);
    } else if (e.key === "Tab" && !usesNativeDialog()) {
      const focusables = fallbackFocusableElements();
      if (!focusables.length) {
        e.preventDefault();
        try { $lightbox.focus(); } catch (ignored) {}
        return;
      }
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      if (!$lightbox.contains(document.activeElement)) {
        e.preventDefault();
        first.focus();
      } else if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    }
  });

  /* 原生 dialog 的 Esc/关闭按钮都会触发 close，统一释放媒体资源 */
  $lightbox.addEventListener("close", function () { cleanupLightbox(); restoreFocus(); });

  /* Mouse wheel zoom */
  $lightbox.addEventListener("wheel", function (e) {
    if (!isImageItem()) return;
    e.preventDefault();
    const delta = e.deltaY > 0 ? 0.9 : 1.1;
    lbScale = Math.min(Math.max(lbScale * delta, 0.5), 8);
    applyTransform();
  }, { passive: false });

  /* ── Mouse drag ─────────────────────────────── */
  $inner.addEventListener("mousedown", function (e) {
    if (e.button !== 0 || !isImageItem()) return;
    isDragging = true; dragMoved = false;
    dragStartX = e.clientX; dragStartY = e.clientY;
    dragOriginX = lbX; dragOriginY = lbY;
    this.classList.add("dragging");
  });

  document.addEventListener("mousemove", function (e) {
    if (!isDragging) return;
    dragMoved = true;
    lbX = dragOriginX + (e.clientX - dragStartX);
    lbY = dragOriginY + (e.clientY - dragStartY);
    applyTransform();
  });

  document.addEventListener("mouseup", function () {
    isDragging = false;
    if ($inner) $inner.classList.remove("dragging");
  });

  /* Click-on-backdrop closes (only when not dragged) */
  $inner.addEventListener("click", function (e) {
    if (e.target === this && !dragMoved) closeLightbox();
  });

  /* At base zoom, one finger swipes; when zoomed, it pans. */
  $inner.addEventListener("touchstart", function (e) {
    if (!isImageItem()) return;
    if (e.touches.length > 1) {
      pinching = true;
      swipeStart = null;
      isDragging = false;
      lastPinchDist = Math.hypot(
        e.touches[0].clientX - e.touches[1].clientX,
        e.touches[0].clientY - e.touches[1].clientY
      );
      return;
    }
    if (pinching) return;
    const touch = e.touches[0];
    dragMoved = false;
    dragStartX = touch.clientX;
    dragStartY = touch.clientY;
    dragOriginX = lbX;
    dragOriginY = lbY;
    isDragging = lbScale > 1;
    swipeStart = isDragging ? null : { x: touch.clientX, y: touch.clientY };
  }, { passive: true });

  $inner.addEventListener("touchmove", function (e) {
    if (!isImageItem()) return;
    if (e.cancelable) e.preventDefault();
    dragMoved = true;
    if (e.touches.length >= 2) {
      const dist = Math.hypot(
        e.touches[0].clientX - e.touches[1].clientX,
        e.touches[0].clientY - e.touches[1].clientY
      );
      if (lastPinchDist > 0) {
        lbScale = Math.min(Math.max(lbScale * (dist / lastPinchDist), 1), 8);
        if (lbScale === 1) lbX = lbY = 0;
        applyTransform();
      }
      lastPinchDist = dist;
    } else if (!pinching && isDragging && e.touches.length === 1) {
      lbX = dragOriginX + e.touches[0].clientX - dragStartX;
      lbY = dragOriginY + e.touches[0].clientY - dragStartY;
      applyTransform();
    }
  }, { passive: false });

  function resetTouch() {
    isDragging = false;
    pinching = false;
    lastPinchDist = 0;
    swipeStart = null;
  }

  $inner.addEventListener("touchend", function (e) {
    if (!isImageItem() || e.touches.length) return;
    const touch = e.changedTouches[0];
    if (swipeStart && touch) {
      const dx = touch.clientX - swipeStart.x;
      const dy = touch.clientY - swipeStart.y;
      if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy) * 1.5) {
        if (e.cancelable) e.preventDefault();
        lbNavigate(dx < 0 ? 1 : -1);
      }
    }
    resetTouch();
  }, { passive: false });
  $inner.addEventListener("touchcancel", resetTouch);

  // Expose for HTML onclick handlers
  window.closeLightbox = closeLightbox;
  window.lbNavigate = lbNavigate;

})();
