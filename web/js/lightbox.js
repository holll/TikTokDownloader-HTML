(function () {
  "use strict";

  /* ── State ──────────────────────────────────────────────────── */
  let lbScale = 1, lbX = 0, lbY = 0;
  let isDragging = false;
  let dragStartX = 0, dragStartY = 0;
  let dragOriginX = 0, dragOriginY = 0;
  let dragMoved = false;
  let lastPinchDist = 0;
  let swipeStartX = 0, swipeStartY = 0;
  let lbGroup = [], lbIndex = 0;

  /* ── Cached DOM references ──────────────────────────────────── */
  let $lightbox, $content, $counter, $prev, $next, $inner, $close;

  /* 将各页面里相同的 div.lightbox 一次性升级为原生 dialog */
  function convertToNativeDialog() {
    const el = document.getElementById("lightbox");
    if (!el || el.tagName === "DIALOG") return el;
    if (typeof HTMLDialogElement === "undefined" ||
        typeof HTMLDialogElement.prototype.showModal !== "function") {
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

    releaseMedia();
    lbIndex = idx;
    lbScale = 1; lbX = 0; lbY = 0;

    if (item.type === "video") {
      const video = document.createElement("video");
      video.controls = true;
      video.playsInline = true;
      video.setAttribute("playsinline", "");
      video.setAttribute("webkit-playsinline", "");
      video.setAttribute("preload", "metadata");
      video.src = item.src || "";
      video.style.maxWidth = "90vw";
      video.style.maxHeight = "90vh";
      $content.appendChild(video);
    } else {
      const img = document.createElement("img");
      img.alt = "媒体图片 " + (idx + 1);
      img.draggable = false;
      img.src = item.src || "";
      img.style.maxWidth = "90vw";
      img.style.maxHeight = "90vh";
      img.style.objectFit = "contain";
      img.style.transformOrigin = "center center";
      img.style.userSelect = "none";
      img.style.pointerEvents = "none";
      img.style.touchAction = "none";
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
      document.body.style.overflow = "";
    }
    lbScale = 1; lbX = 0; lbY = 0;
    lbGroup = []; lbIndex = 0;
    isDragging = false;
    lastPinchDist = 0;
    swipeStartX = 0;
    swipeStartY = 0;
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
    isDragging = false;
    dragMoved = false;

    if (usesNativeDialog()) {
      if (!$lightbox.open) $lightbox.showModal();
    } else {
      $lightbox.classList.add("active");
      if ($lightbox.tagName === "DIALOG") {
        $lightbox.setAttribute("open", "");
      } else {
        document.body.style.overflow = "hidden";
      }
    }
    lbShowImage(parseInt(el.dataset.idx, 10) || 0);
  };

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
  }

  /* ── Event listeners ─────────────────────────────────────────── */

  cacheDom();

  /* Click-outside-to-close */
  $lightbox.addEventListener("click", function (e) {
    if (e.target === this) closeLightbox();
  });

  /* Keyboard: Esc 由原生 modal dialog 处理 */
  document.addEventListener("keydown", function (e) {
    if (!isLightboxOpen()) return;
    if (e.key === "Escape") {
      if (!usesNativeDialog()) closeLightbox();
    } else if (e.key === "ArrowLeft") {
      lbNavigate(-1);
    } else if (e.key === "ArrowRight") {
      lbNavigate(1);
    }
  });

  /* 原生 dialog 的 Esc/关闭按钮都会触发 close，统一释放媒体资源 */
  $lightbox.addEventListener("close", cleanupLightbox);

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

  /* ── Touch: drag + pinch + swipe ─────────────── */
  $inner.addEventListener("touchstart", function (e) {
    if (e.touches.length === 2) {
      lastPinchDist = Math.hypot(
        e.touches[0].clientX - e.touches[1].clientX,
        e.touches[0].clientY - e.touches[1].clientY
      );
      isDragging = false;
    } else if (e.touches.length === 1) {
      swipeStartX = e.touches[0].clientX;
      swipeStartY = e.touches[0].clientY;
      if (isImageItem()) {
        isDragging = true;
        dragMoved = false;
        dragStartX = e.touches[0].clientX;
        dragStartY = e.touches[0].clientY;
        dragOriginX = lbX;
        dragOriginY = lbY;
      }
    }
  }, { passive: false });

  $inner.addEventListener("touchmove", function (e) {
    if (e.touches.length === 2) {
      e.preventDefault();
      const dist = Math.hypot(
        e.touches[0].clientX - e.touches[1].clientX,
        e.touches[0].clientY - e.touches[1].clientY
      );
      if (lastPinchDist > 0) {
        lbScale = Math.min(Math.max(lbScale * (dist / lastPinchDist), 0.5), 8);
        applyTransform();
      }
      lastPinchDist = dist;
    } else if (e.touches.length === 1 && isDragging) {
      e.preventDefault();
      dragMoved = true;
      lbX = dragOriginX + (e.touches[0].clientX - dragStartX);
      lbY = dragOriginY + (e.touches[0].clientY - dragStartY);
      applyTransform();
    }
  }, { passive: false });

  $inner.addEventListener("touchend", function (e) {
    if (!dragMoved && swipeStartX !== 0) {
      const touch = e.changedTouches[0];
      if (touch) {
        const dx = touch.clientX - swipeStartX;
        const dy = touch.clientY - swipeStartY;
        if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy) * 1.5) {
          lbNavigate(dx < 0 ? 1 : -1);
        }
      }
    }
    isDragging = false;
    lastPinchDist = 0;
    swipeStartX = 0;
    swipeStartY = 0;
  });

  // Expose for HTML onclick handlers
  window.closeLightbox = closeLightbox;
  window.lbNavigate = lbNavigate;

})();
