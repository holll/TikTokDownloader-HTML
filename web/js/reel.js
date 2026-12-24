/* ── Reel 模式：仿抖音全屏上下滑动刷内容 ──────────────────────
   依赖 app.js 中的全局函数：fetchJSON、escapeHTML、highlightHashtags
   ──────────────────────────────────────────────────────────── */
(function () {
  'use strict';

  var REEL_LIMIT = 10;
  var MAX_SLIDES = 24;

  // ── 状态 ──────────────────────────────────────────────────────
  var reelPosts = [];
  var reelLoading = false;
  var reelExhausted = false;
  var reelErrored = false;
  var reelMuted = true;
  var reelObserver = null;
  var reelGeneration = 0;
  var reelAbort = null;
  var activeSlide = null;
  var statusEl = null;
  var reelFallbackScroll = null;
  var reelFallbackRaf = 0;
  var reelOpener = null;
  var reelBodyOverflow = '';
  var viewportResizeTimer = 0;
  var viewportResizeRaf = 0;
  var reelGestureBound = false;
  var reelScrollTimer = 0;
  var reelScrolling = false;
  var pendingSlide = null;
  var reelSettleBound = false;
  var wasHidden = false;

  // ── DOM 引用（页面加载后缓存） ──────────────────────────────────
  var overlay, container, closeBtn, muteBtn;

  function initDOMRefs() {
    overlay   = document.getElementById('reel-overlay');
    container = document.getElementById('reel-container');
    closeBtn  = document.getElementById('reel-close-btn');
    muteBtn   = document.getElementById('reel-mute-btn');
  }

  function classifySwipe(start, current, threshold) {
    var dx = current.x - start.x;
    var dy = current.y - start.y;
    var limit = threshold || 8;
    if (Math.abs(dx) < limit && Math.abs(dy) < limit) return null;
    if (Math.abs(dx) > Math.abs(dy) * 1.15) return 'horizontal';
    if (Math.abs(dy) > Math.abs(dx) * 1.15) return 'vertical';
    return null;
  }

  function supportsNativeDialog() {
    return !!overlay && typeof overlay.showModal === 'function' && typeof overlay.close === 'function';
  }

  function isReelOpen() {
    return !!overlay && (overlay.open === true || overlay.classList.contains('active'));
  }

  function restoreReelFocus() {
    if (reelOpener && reelOpener.isConnected) {
      try { reelOpener.focus({ preventScroll: true }); } catch (err) { try { reelOpener.focus(); } catch (ignored) {} }
    }
    reelOpener = null;
  }

  function openReel() {
    if (!overlay) initDOMRefs();
    if (!overlay || isReelOpen()) return;

    // 每次打开都是全新会话：清掉旧 observer/媒体/DOM，并让旧请求失效
    cleanupReel();
    pausePageVideos();
    reelOpener = document.activeElement instanceof HTMLElement ? document.activeElement : null;

    if (supportsNativeDialog()) {
      overlay.showModal();
    } else {
      overlay.setAttribute('role', 'dialog');
      overlay.setAttribute('aria-modal', 'true');
      overlay.setAttribute('aria-label', overlay.getAttribute('aria-label') || 'Reel 全屏浏览');
      overlay.classList.add('active');
      overlay.setAttribute('open', '');
      reelBodyOverflow = document.body.style.overflow;
      document.body.style.overflow = 'hidden';
      if (closeBtn) closeBtn.focus();
    }

    updateMuteBtn();
    if (container) container.scrollTop = 0;
    loadMore(true);
  }

  // ── 关闭 Reel ─────────────────────────────────────────────────
  function closeReel() {
    if (!overlay) return;
    if (supportsNativeDialog() && overlay.open) overlay.close();
    else {
      overlay.removeAttribute('open');
      overlay.classList.remove('active');
      document.body.style.overflow = reelBodyOverflow;
      cleanupReel();
      restoreReelFocus();
    }
  }

  // 关闭/重开时释放全部资源，并让在途请求老化
  function cleanupReel() {
    reelGeneration++;
    if (reelAbort) {
      try { reelAbort.abort(); } catch (err) {}
      reelAbort = null;
    }
    reelLoading = false;
    reelExhausted = false;
    reelErrored = false;
    reelPosts = [];
    activeSlide = null;

    if (reelObserver) {
      reelObserver.disconnect();
      reelObserver = null;
    }
    if (reelFallbackScroll && container) {
      container.removeEventListener('scroll', reelFallbackScroll);
      reelFallbackScroll = null;
    }
    if (reelFallbackRaf) {
      cancelAnimationFrame(reelFallbackRaf);
      reelFallbackRaf = 0;
    }
    if (viewportResizeTimer) { clearTimeout(viewportResizeTimer); viewportResizeTimer = 0; }
    if (viewportResizeRaf) { cancelAnimationFrame(viewportResizeRaf); viewportResizeRaf = 0; }

    if (container) {
      var slides = container.querySelectorAll('.reel-slide');
      for (var i = 0; i < slides.length; i++) releaseSlideMedia(slides[i]);
      if (typeof container.replaceChildren === 'function') {
        container.replaceChildren();
      } else {
        container.textContent = '';
      }
      container.scrollTop = 0;
    }
    statusEl = null;

    if (overlay) { overlay.classList.remove('active'); overlay.removeAttribute('open'); }
    if (closeBtn) closeBtn.classList.remove('reel-visible');
    if (muteBtn) muteBtn.classList.remove('reel-visible');
    if (!supportsNativeDialog()) document.body.style.overflow = reelBodyOverflow;
  }

  // ── 状态占位（加载 / 空 / 可重试错误） ─────────────────────────
  function removeStatus() {
    if (statusEl && statusEl.parentNode) {
      statusEl.parentNode.removeChild(statusEl);
    }
    statusEl = null;
  }

  function showStatus(message, opts) {
    removeStatus();
    if (!container) return;

    var el = document.createElement('div');
    el.className = 'reel-loading-slide reel-status';

    var text = document.createElement('div');
    text.className = 'reel-status-text';
    text.textContent = message;
    el.appendChild(text);

    if (opts && opts.error) {
      el.classList.add('reel-status-error');
      el.setAttribute('role', 'alert');
    } else {
      el.setAttribute('role', 'status');
    }

    if (opts && opts.retry) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'reel-retry-btn';
      btn.textContent = '重试';
      btn.addEventListener('click', function () { loadMore(true); });
      el.appendChild(btn);
    }

    container.appendChild(el);
    statusEl = el;
  }

  // ── 加载更多（带代际/abort/错误重试/终止判断） ──────────────────
  function loadMore(force) {
    if (reelLoading || reelExhausted) return Promise.resolve();
    if (reelErrored && !force) return Promise.resolve();

    reelErrored = false;
    showStatus('加载中...', null);

    return fetchMore().then(function (result) {
      if (!result || result.stale || result.aborted) return;
      removeStatus();

      if (result.error) {
        reelErrored = true;
        showStatus(
          '加载失败。' + listErrorMessage(result.error),
          { error: true, retry: true }
        );
        return;
      }

      if (result.posts.length) renderSlides(result.posts);
      if (reelPosts.length === 0) {
        showStatus('暂无内容', null);
        return;
      }
      updateMediaWindow();
    });
  }

  // ── 从 API 拉取随机数据 ────────────────────────────────────────
  function fetchMore() {
    if (reelLoading || reelExhausted) {
      return Promise.resolve({ posts: [], stale: true });
    }

    var generation = reelGeneration;
    var controller = typeof AbortController === 'function' ? new AbortController() : null;
    reelAbort = controller;
    reelLoading = true;

    var fetchOptions = controller ? { signal: controller.signal } : undefined;
    return fetchJSON('/api/random?limit=' + REEL_LIMIT, fetchOptions)
      .then(function (data) {
        if (generation !== reelGeneration) {
          return { posts: [], stale: true };
        }
        var posts = (data && Array.isArray(data.posts)) ? data.posts : [];
        var total = (data && typeof data.total === 'number') ? data.total : null;
        reelPosts = reelPosts.concat(posts);

        // 短批、空批或总量已不超过单批上限：不再发起新请求
        if (posts.length < REEL_LIMIT ||
            (total !== null && total <= REEL_LIMIT)) {
          reelExhausted = true;
        }
        return { posts: posts };
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') {
          return { posts: [], aborted: true };
        }
        if (generation !== reelGeneration) {
          return { posts: [], stale: true };
        }
        console.error('[reel] fetch error:', err);
        return { posts: [], error: err };
      })
      .finally(function () {
        if (generation === reelGeneration) {
          reelLoading = false;
          if (reelAbort === controller) reelAbort = null;
        }
      });
  }

  // ── 渲染一批 slide 并追加到容器 ──────────────────────────────
  function renderSlides(posts) {
    ensureObserver();
    var frag = document.createDocumentFragment();
    posts.forEach(function (post) {
      var slide = buildSlide(post);
      frag.appendChild(slide);
      if (reelObserver) reelObserver.observe(slide);
    });
    container.appendChild(frag);
    trimSlides();
    scheduleFallbackActive();
  }

  // 显式 DOM 上限：移除离当前 slide 较远（靠前）的 slide
  function stabilizeViewportAfterResize() {
    if (!container || !isReelOpen()) return;
    if (viewportResizeRaf) cancelAnimationFrame(viewportResizeRaf);
    viewportResizeRaf = requestAnimationFrame(function () {
      viewportResizeRaf = 0;
      var slides = container.querySelectorAll('.reel-slide');
      var idx = activeSlide ? Array.prototype.indexOf.call(slides, activeSlide) : Math.round(container.scrollTop / Math.max(container.clientHeight, 1));
      if (idx < 0) idx = 0;
      var oldSnap = container.style.scrollSnapType;
      container.style.scrollSnapType = 'none';
      container.scrollTop = idx * container.clientHeight;
      requestAnimationFrame(function () {
        requestAnimationFrame(function () {
          container.style.scrollSnapType = oldSnap;
          scheduleFallbackActive();
        });
      });
    });
  }

  function handleViewportResize() {
    if (!isReelOpen()) return;
    if (viewportResizeTimer) clearTimeout(viewportResizeTimer);
    viewportResizeTimer = setTimeout(function () {
      viewportResizeTimer = 0;
      stabilizeViewportAfterResize();
    }, 120);
  }

  function handleReelKeydown(e) {
    if (!isReelOpen() || supportsNativeDialog()) return;
    if (e.key === 'Escape') { e.preventDefault(); closeReel(); return; }
    if (e.key !== 'Tab') return;
    var focusables = Array.prototype.slice.call(overlay.querySelectorAll('button:not([hidden]), [href], [tabindex]:not([tabindex="-1"])'))
      .filter(function (el) { return el.offsetParent !== null && !el.disabled; });
    if (!focusables.length) return;
    var first = focusables[0], last = focusables[focusables.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  }

  function trimSlides() {
    if (!container) return;
    var slides = container.querySelectorAll('.reel-slide');
    if (slides.length <= MAX_SLIDES) return;

    var slideHeight = container.clientHeight || window.innerHeight || 1;
    var activeIdx = activeSlide
      ? Array.prototype.indexOf.call(slides, activeSlide)
      : Math.round(container.scrollTop / slideHeight);
    if (activeIdx < 0) activeIdx = 0;

    var fromStart = Math.min(slides.length - MAX_SLIDES, activeIdx);
    for (var i = 0; i < fromStart; i++) removeSlide(slides[i]);

    slides = container.querySelectorAll('.reel-slide');
    var excess = slides.length - MAX_SLIDES;
    for (var j = slides.length - 1; j >= 0 && excess > 0; j--) {
      if (slides[j] === activeSlide) continue;
      removeSlide(slides[j]);
      excess--;
    }

    if (fromStart > 0) {
      container.scrollTop = Math.max(0, container.scrollTop - fromStart * slideHeight);
    }
  }

  function removeSlide(slide) {
    releaseSlideMedia(slide);
    if (reelObserver) reelObserver.unobserve(slide);
    if (slide.parentNode) slide.parentNode.removeChild(slide);
    if (activeSlide === slide) activeSlide = null;
  }

  // ── 构建单个 slide ────────────────────────────────────────────
  function buildSlide(post) {
    var slide = document.createElement('div');
    slide.className = 'reel-slide';
    slide.dataset.idx = reelPosts.indexOf(post);

    var media = post.media || [];
    var hasVideo = media.some(function (m) { return m.type === 'video'; });

    if (hasVideo) {
      buildVideoSlide(slide, post);
    } else {
      buildImageSlide(slide, post);
    }

    // 底部信息叠加层
    var info = document.createElement('div');
    info.className = 'reel-info';

    var nick = document.createElement('div');
    nick.className = 'reel-nickname';
    nick.textContent = '@' + (post.nickname || post.uid || '');

    var desc = document.createElement('div');
    desc.className = 'reel-desc';
    desc.innerHTML = highlightHashtags(post.desc);

    info.appendChild(nick);
    info.appendChild(desc);
    slide.appendChild(info);

    return slide;
  }

  // 视频 slide（src 延迟到邻近时才分配）
  function buildVideoSlide(slide, post) {
    var media = post.media || [];
    var videoMedia = null;
    for (var i = 0; i < media.length; i++) {
      if (media[i].type === 'video') { videoMedia = media[i]; break; }
    }
    if (!videoMedia) return;

    var video = document.createElement('video');
    video.className = 'reel-video';
    video.dataset.reelSrc = videoMedia.url || '';
    video.muted = reelMuted;
    video.playsInline = true;
    video.setAttribute('playsinline', '');
    video.setAttribute('webkit-playsinline', '');
    video.loop = true;
    video.preload = 'metadata';
    var poster = videoMedia.poster || videoMedia.poster_url || videoMedia.thumbnail || '';
    if (poster) video.setAttribute('poster', poster);

    var status = document.createElement('div');
    status.className = 'reel-media-status';
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.textContent = '正在加载视频…';

    var playback = document.createElement('button');
    playback.type = 'button';
    playback.className = 'reel-playback-btn';
    playback.textContent = '点按播放';
    playback.setAttribute('aria-label', '播放视频');
    playback.hidden = true;
    playback.addEventListener('click', function () {
      var current = slide.querySelector('video.reel-video');
      if (current && !current.paused) { current.pause(); } else { playSlideVideo(slide); }
    });
    if (window.MediaRuntime) {
      MediaRuntime.bindStatus(video, status, function () { showPlaybackFallback(slide, true); }, { waitForFrame: true });
    }
    video.addEventListener('playing', function () {
      setVideoStatus(slide, '', false);
      var btn = slide.querySelector('.reel-playback-btn');
      if (btn && slide === activeSlide) { btn.hidden = true; }
    });
    video.addEventListener('pause', function () {
      var btn = slide.querySelector('.reel-playback-btn');
      if (btn && slide === activeSlide && !video.ended) { btn.textContent = '点按播放'; btn.setAttribute('aria-label', '播放视频'); btn.hidden = false; }
    });
    slide.appendChild(video);
    slide.appendChild(status);
    slide.appendChild(playback);
    slide.dataset.type = 'video';
  }

  // 图集 slide（src 延迟到邻近时才分配）
  function buildImageSlide(slide, post) {
    var media = post.media || [];
    var imgMedia = media.filter(function (m) { return m.type === 'image'; });
    if (imgMedia.length === 0) return;

    var track = document.createElement('div');
    track.className = 'reel-img-track';

    imgMedia.forEach(function (m) {
      var item = document.createElement('div');
      item.className = 'reel-img-item';

      var img = document.createElement('img');
      img.dataset.reelSrc = m.url || '';
      img.alt = '作品图片';

      item.appendChild(img);
      track.appendChild(item);
    });

    slide.appendChild(track);
    slide.dataset.type = 'image';

    // 多张图时渲染点指示器
    if (imgMedia.length > 1) {
      var dots = buildDots(imgMedia.length);
      slide.appendChild(dots);
      bindDotSync(track, dots);
    }
  }

  // 点指示器
  function buildDots(count) {
    var wrap = document.createElement('div');
    wrap.className = 'reel-dots';
    wrap.setAttribute('role', 'group');
    wrap.setAttribute('aria-label', '第 1 张，共 ' + count + ' 张');
    for (var i = 0; i < count; i++) {
      var dot = document.createElement('div');
      dot.className = 'reel-dot' + (i === 0 ? ' active' : '');
      dot.setAttribute('aria-hidden', 'true');
      wrap.appendChild(dot);
    }
    return wrap;
  }

  // 图集横向滚动时同步点指示器，并将手势锁定到一个轴向。
  function bindDotSync(track, dots) {
    var touchStart = null;
    var horizontal = false;
    var vertical = false;
    var startScroll = 0;
    var allDots = dots.querySelectorAll('.reel-dot');
    var lastIndex = -1;
    var rafId = 0;
    var slide = track.parentElement;

    function syncDotsNow() {
      rafId = 0;
      var idx = Math.max(0, Math.min(
        allDots.length - 1,
        Math.round(track.scrollLeft / Math.max(track.clientWidth, 1))
      ));
      if (idx === lastIndex) return;
      lastIndex = idx;
      for (var i = 0; i < allDots.length; i++) allDots[i].classList.toggle('active', i === idx);
      dots.setAttribute('aria-label', '第 ' + (idx + 1) + ' 张，共 ' + allDots.length + ' 张');
    }

    function scheduleSync() {
      if (rafId) return;
      rafId = requestAnimationFrame(syncDotsNow);
    }

    function scrollToX(left) {
      try {
        track.scrollTo({ left: left, behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
      } catch (err) {
        track.scrollLeft = left;
      }
    }

    function moveReelVertically(dy) {
      if (!container || !slide) return;
      var slides = container.querySelectorAll('.reel-slide');
      var index = Array.prototype.indexOf.call(slides, slide);
      if (index < 0) return;
      var next = Math.max(0, Math.min(slides.length - 1, index + (dy < 0 ? 1 : -1)));
      var top = slides[next].offsetTop;
      try {
        container.scrollTo({ top: top, behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
      } catch (err) {
        container.scrollTop = top;
      }
    }

    track.addEventListener('scroll', scheduleSync, { passive: true });
    track.addEventListener('touchstart', function (e) {
      if (e.touches.length !== 1) return;
      touchStart = { x: e.touches[0].clientX, y: e.touches[0].clientY };
      startScroll = track.scrollLeft;
      horizontal = false;
      vertical = false;
    }, { passive: true });
    track.addEventListener('touchmove', function (e) {
      if (!touchStart || e.touches.length !== 1) return;
      var current = { x: e.touches[0].clientX, y: e.touches[0].clientY };
      var axis = (!horizontal && !vertical) ? classifySwipe(touchStart, current) : null;
      if (!horizontal && !vertical && !axis) return;
      if (axis === 'horizontal') horizontal = true;
      if (axis === 'vertical') vertical = true;
      var dx = current.x - touchStart.x;
      if (e.cancelable) e.preventDefault();
      e.stopPropagation();
      if (horizontal) {
        var maxScroll = Math.max(0, track.scrollWidth - track.clientWidth);
        track.scrollLeft = Math.max(0, Math.min(maxScroll, startScroll - dx));
      }
    }, { passive: false });
    track.addEventListener('touchend', function (e) {
      if (!touchStart) return;
      var dx = e.changedTouches[0].clientX - touchStart.x;
      var dy = e.changedTouches[0].clientY - touchStart.y;
      if (e.cancelable && (horizontal || vertical)) e.preventDefault();
      if (horizontal || vertical) e.stopPropagation();
      if (horizontal) {
        var current = Math.round(startScroll / Math.max(track.clientWidth, 1));
        var direction = Math.abs(dx) > 30 ? (dx < 0 ? 1 : -1) : 0;
        var target = Math.max(0, Math.min(allDots.length - 1, current + direction));
        scrollToX(target * track.clientWidth);
        scheduleSync();
      } else if (vertical && Math.abs(dy) > 30) {
        moveReelVertically(dy);
      }
      touchStart = null;
      horizontal = false;
      vertical = false;
    }, { passive: false });
    track.addEventListener('touchcancel', function () {
      touchStart = null;
      horizontal = false;
      vertical = false;
    });
  }

  // ── 媒体按邻近窗口分配/释放 src ────────────────────────────────
  function assignSlideMedia(slide, distance) {
    if (!slide) return;
    var priority = distance === 0 ? 'auto' : distance === 1 ? 'auto' : 'metadata';

    var video = slide.querySelector('video.reel-video');
    if (video) {
      var videoSrc = video.getAttribute('data-reel-src');
      video.preload = priority;
      if (videoSrc && video.getAttribute('src') !== videoSrc) {
        video.muted = reelMuted;
        video.setAttribute('src', videoSrc);
        if (priority === 'auto') video.load();
      } else if (priority === 'auto' && video.readyState < 3) {
        video.load();
      }
      return;
    }

    var track = slide.querySelector('.reel-img-track');
    var imgs = slide.querySelectorAll('img[data-reel-src]');
    var current = track ? Math.round(track.scrollLeft / Math.max(track.clientWidth, 1)) : 0;
    for (var i = 0; i < imgs.length; i++) {
      var item = imgs[i].parentElement;
      var itemIndex = item && item.parentElement
        ? Array.prototype.indexOf.call(item.parentElement.children, item) : i;
      var shouldKeep = Math.abs(itemIndex - current) <= (distance === 0 ? 1 : 0);
      var imgSrc = imgs[i].getAttribute('data-reel-src');
      if (shouldKeep && imgSrc && imgs[i].getAttribute('src') !== imgSrc) {
        imgs[i].setAttribute('decoding', 'async');
        imgs[i].setAttribute('src', imgSrc);
      } else if (!shouldKeep && imgs[i].hasAttribute('src')) {
        imgs[i].removeAttribute('src');
      }
    }
  }

  function releaseSlideMedia(slide) {
    if (!slide) return;

    var playback = slide.querySelector('.reel-playback-btn');
    if (playback) playback.hidden = true;
    var videos = slide.querySelectorAll('video');
    for (var i = 0; i < videos.length; i++) {
      if (!videos[i].paused) videos[i].pause();
      if (videos[i].hasAttribute('src')) {
        videos[i].removeAttribute('src');
        videos[i].load();
      }
    }

    var imgs = slide.querySelectorAll('img[data-reel-src]');
    for (var j = 0; j < imgs.length; j++) {
      if (imgs[j].hasAttribute('src')) imgs[j].removeAttribute('src');
    }
  }

  function updateMediaWindow() {
    if (!container || !activeSlide) return;
    var slides = container.querySelectorAll('.reel-slide');
    var activeIdx = Array.prototype.indexOf.call(slides, activeSlide);
    if (activeIdx < 0) return;

    for (var i = 0; i < slides.length; i++) {
      var distance = i - activeIdx;
      if (Math.abs(distance) <= 1) assignSlideMedia(slides[i], distance);
      else releaseSlideMedia(slides[i]);
    }
  }

  function settleReelSlide() {
    if (!container) return;
    if (reelScrollTimer) { clearTimeout(reelScrollTimer); reelScrollTimer = 0; }
    reelScrolling = false;
    var slide = pendingSlide || fallbackVisibleSlide();
    pendingSlide = null;
    if (slide) activateSlide(slide);
  }

  function markReelScrolling() {
    if (!container) return;
    reelScrolling = true;
    if (reelScrollTimer) clearTimeout(reelScrollTimer);
    if (!('onscrollend' in container)) {
      reelScrollTimer = setTimeout(settleReelSlide, 140);
    }
  }

  function prewarmSlide(slide) {
    if (!slide || !container) return;
    var slides = container.querySelectorAll('.reel-slide');
    var index = Array.prototype.indexOf.call(slides, slide);
    var activeIndex = activeSlide ? Array.prototype.indexOf.call(slides, activeSlide) : index;
    if (index < 0 || activeIndex < 0 || Math.abs(index - activeIndex) > 1) return;
    assignSlideMedia(slide, index - activeIndex);
  }

  function bindReelSettleEvents() {
    if (reelSettleBound || !container) return;
    reelSettleBound = true;
    container.addEventListener('scroll', markReelScrolling, { passive: true });
    if ('onscrollend' in container) container.addEventListener('scrollend', settleReelSlide, { passive: true });
    if ('onscrollsnapchanging' in container) {
      container.addEventListener('scrollsnapchanging', function (event) {
        pendingSlide = event.snapTargetBlock || pendingSlide;
        prewarmSlide(pendingSlide);
      }, { passive: true });
    }
    if ('onscrollsnapchange' in container) {
      container.addEventListener('scrollsnapchange', function (event) {
        pendingSlide = event.snapTargetBlock || pendingSlide;
        settleReelSlide();
      }, { passive: true });
    }
  }

  function bindVisibilityLifecycle() {
    document.addEventListener('visibilitychange', function () {
      if (document.hidden) {
        wasHidden = true;
        pauseAllVideos();
        return;
      }
      if (wasHidden) {
        wasHidden = false;
        pendingSlide = activeSlide;
        settleReelSlide();
      }
    });
  }

  function bindReelGesture() {
    if (reelGestureBound || !container) return;
    reelGestureBound = true;
    var start = null;
    var vertical = false;

    container.addEventListener('touchstart', function (e) {
      if (e.touches.length !== 1) return;
      start = { x: e.touches[0].clientX, y: e.touches[0].clientY };
      vertical = false;
    }, { passive: true });

    container.addEventListener('touchmove', function (e) {
      if (!start || e.touches.length !== 1) return;
      var current = { x: e.touches[0].clientX, y: e.touches[0].clientY };
      var axis = vertical ? 'vertical' : classifySwipe(start, current);
      if (!axis) return;
      if (axis !== 'vertical') return;
      vertical = true;
      if (e.cancelable) e.preventDefault();
      e.stopPropagation();
    }, { passive: false });

    container.addEventListener('touchend', function (e) {
      if (!start) return;
      var dy = e.changedTouches[0].clientY - start.y;
      if (vertical && Math.abs(dy) > 30) {
        if (e.cancelable) e.preventDefault();
        e.stopPropagation();
        var slides = container.querySelectorAll('.reel-slide');
        var current = activeSlide ? Array.prototype.indexOf.call(slides, activeSlide) : Math.round(container.scrollTop / Math.max(container.clientHeight, 1));
        var next = Math.max(0, Math.min(slides.length - 1, current + (dy < 0 ? 1 : -1)));
        var top = slides[next] ? slides[next].offsetTop : container.scrollTop;
        try {
          container.scrollTo({ top: top, behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
        } catch (err) {
          container.scrollTop = top;
        }
      }
      start = null;
      vertical = false;
    }, { passive: false });
    container.addEventListener('touchcancel', function () { start = null; vertical = false; }, { passive: true });
  }

  // ── IntersectionObserver：进入/离开视口时控制视频 ──────────────
  function prefersReducedMotion() {
    return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }

  function activateSlide(slide) {
    if (!slide || slide === activeSlide && activeSlide) return;
    if (activeSlide && activeSlide !== slide) {
      var playback = activeSlide.querySelector('.reel-playback-btn');
      if (playback) {
        if (document.activeElement === playback && closeBtn) closeBtn.focus({ preventScroll: true });
        playback.hidden = true;
      }
    }
    activeSlide = slide;
    pauseAllVideos();
    updateMediaWindow();
    if (prefersReducedMotion()) showPlaybackFallback(activeSlide, false);
    else playSlideVideo(activeSlide);
    maybeLoadMore();
  }

  function fallbackVisibleSlide() {
    if (!container) return null;
    var slides = container.querySelectorAll('.reel-slide');
    if (!slides.length) return null;
    var center = container.scrollTop + container.clientHeight / 2;
    var nearest = slides[0];
    var distance = Infinity;
    for (var i = 0; i < slides.length; i++) {
      var slideCenter = slides[i].offsetTop + slides[i].offsetHeight / 2;
      var nextDistance = Math.abs(slideCenter - center);
      if (nextDistance < distance) { distance = nextDistance; nearest = slides[i]; }
    }
    return nearest;
  }

  function scheduleFallbackActive() {
    if (reelObserver || !container || reelFallbackRaf) return;
    reelFallbackRaf = requestAnimationFrame(function () {
      reelFallbackRaf = 0;
      var slide = fallbackVisibleSlide();
      if (reelScrolling) {
        pendingSlide = slide;
        prewarmSlide(slide);
      } else {
        activateSlide(slide);
      }
    });
  }

  function ensureFallbackObserver() {
    if (reelFallbackScroll || !container) return;
    reelFallbackScroll = function () { scheduleFallbackActive(); };
    container.addEventListener('scroll', reelFallbackScroll, { passive: true });
  }

  function ensureObserver() {
    if (reelObserver || !container) return;
    if (typeof IntersectionObserver !== 'function') {
      ensureFallbackObserver();
      return;
    }
    reelObserver = new IntersectionObserver(function (entries) {
      var entering = null;
      entries.forEach(function (entry) {
        if (entry.isIntersecting && (!entering || entry.intersectionRatio >= entering.intersectionRatio)) entering = entry;
        else if (!entry.isIntersecting) {
          var leavingVideo = entry.target.querySelector('video');
          if (leavingVideo) leavingVideo.pause();
        }
      });
      if (entering) {
        if (reelScrolling) {
          pendingSlide = entering.target;
          prewarmSlide(entering.target);
        } else {
          activateSlide(entering.target);
        }
      }
    }, { threshold: 0.6, root: container });
  }

  function maybeLoadMore() {
    if (!activeSlide || reelErrored) return;
    var slides = container.querySelectorAll('.reel-slide');
    var idx = Array.prototype.indexOf.call(slides, activeSlide);
    if (idx >= slides.length - 3) loadMore(false);
  }

  // ── 静音切换 ──────────────────────────────────────────────────
  function toggleMute() {
    reelMuted = !reelMuted;
    if (container) {
      var videos = container.querySelectorAll('video');
      for (var i = 0; i < videos.length; i++) {
        videos[i].muted = reelMuted;
      }
    }
    updateMuteBtn();
  }

  function updateMuteBtn() {
    if (!muteBtn) return;
    muteBtn.textContent = reelMuted ? '\uD83D\uDD07' : '\uD83D\uDD0A';
    muteBtn.title = reelMuted ? '取消静音' : '静音';
    muteBtn.setAttribute('aria-label', reelMuted ? '取消静音' : '静音');
  }

  // ── 工具 ──────────────────────────────────────────────────────
  function pauseAllVideos() {
    if (!container) return;
    var videos = container.querySelectorAll('video');
    for (var i = 0; i < videos.length; i++) {
      if (!videos[i].paused) videos[i].pause();
    }
  }

  function pausePageVideos() {
    var videos = document.querySelectorAll('video');
    for (var i = 0; i < videos.length; i++) {
      if (container && container.contains(videos[i])) continue;
      if (!videos[i].paused) videos[i].pause();
    }
  }

  function setVideoStatus(slide, message, visible) {
    var status = slide && slide.querySelector('.reel-media-status');
    if (!status) return;
    status.textContent = message || '';
    status.hidden = !visible;
  }

  function showPlaybackFallback(slide, retry) {
    if (!isReelOpen() || slide !== activeSlide) return;
    var btn = slide.querySelector('.reel-playback-btn');
    if (!btn) return;
    btn.textContent = retry ? '无法播放，重试' : '点按播放';
    btn.setAttribute('aria-label', retry ? '重试播放视频' : '播放视频');
    btn.hidden = false;
    setVideoStatus(slide, retry ? '视频暂时无法播放' : '点击按钮开始播放', true);
  }

  function playSlideVideo(slide) {
    if (!slide || slide !== activeSlide) return;
    var video = slide.querySelector('video.reel-video');
    if (!video) return;
    if (video.error) video.load();
    video.muted = reelMuted;
    if (video.readyState < 2) setVideoStatus(slide, '正在加载视频…', true);
    var generation = reelGeneration;
    var playing;
    try {
      playing = window.MediaRuntime ? MediaRuntime.safePlay(video) : video.play();
    } catch (err) {
      showPlaybackFallback(slide, true);
      return;
    }
    if (playing && typeof playing.then === 'function') {
      playing.then(function () {
        if (generation !== reelGeneration || !isReelOpen() || slide !== activeSlide) return;
        var btn = slide.querySelector('.reel-playback-btn');
        if (btn) {
          if (document.activeElement === btn && closeBtn) closeBtn.focus({ preventScroll: true });
          btn.hidden = true;
        }
        setVideoStatus(slide, '', false);
      }).catch(function (err) {
        if (err && err.name === 'AbortError') return;
        if (generation !== reelGeneration || !isReelOpen() || slide !== activeSlide) return;
        showPlaybackFallback(slide, !err || err.name !== 'NotAllowedError');
      });
    }
  }

  // ── DOM 就绪后绑定按钮 ─────────────────────────────────────────
  document.addEventListener('DOMContentLoaded', function () {
    initDOMRefs();
    bindReelSettleEvents();
    bindVisibilityLifecycle();
    bindReelGesture();

    var openBtn = document.getElementById('reel-open-btn');
    if (openBtn) openBtn.addEventListener('click', openReel);
    if (closeBtn) closeBtn.addEventListener('click', closeReel);
    if (muteBtn)  muteBtn.addEventListener('click', toggleMute);

    document.addEventListener('keydown', handleReelKeydown);
    window.addEventListener('resize', handleViewportResize, { passive: true });
    window.addEventListener('orientationchange', handleViewportResize, { passive: true });
    if (window.visualViewport) window.visualViewport.addEventListener('resize', handleViewportResize, { passive: true });

    if (overlay) {
      // 原生 dialog 的关闭（含 Esc / 返回手势 / close()）统一在此清理
      overlay.addEventListener('close', function () {
        if (!overlay.open) { cleanupReel(); restoreReelFocus(); }
      });
    }
  });
})();
