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

  // ── DOM 引用（页面加载后缓存） ──────────────────────────────────
  var overlay, container, closeBtn, muteBtn;

  function initDOMRefs() {
    overlay   = document.getElementById('reel-overlay');
    container = document.getElementById('reel-container');
    closeBtn  = document.getElementById('reel-close-btn');
    muteBtn   = document.getElementById('reel-mute-btn');
  }

  // ── 入口：打开 Reel ───────────────────────────────────────────
  function openReel() {
    if (!overlay) initDOMRefs();
    if (!overlay || overlay.open) return;

    // 每次打开都是全新会话：清掉旧 observer/媒体/DOM，并让旧请求失效
    cleanupReel();
    pausePageVideos();

    try {
      overlay.showModal();
    } catch (err) {
      console.error('[reel] open error:', err);
      return;
    }

    updateMuteBtn();
    if (container) container.scrollTop = 0;
    loadMore(true);
  }

  // ── 关闭 Reel ─────────────────────────────────────────────────
  function closeReel() {
    if (!overlay) return;
    if (overlay.open) overlay.close();
    else cleanupReel();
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

    if (overlay) overlay.classList.remove('active');
    if (closeBtn) closeBtn.classList.remove('reel-visible');
    if (muteBtn) muteBtn.classList.remove('reel-visible');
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
    var controller = new AbortController();
    reelAbort = controller;
    reelLoading = true;

    return fetchJSON('/api/random?limit=' + REEL_LIMIT, { signal: controller.signal })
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
      reelObserver.observe(slide);
    });
    container.appendChild(frag);
    trimSlides();
  }

  // 显式 DOM 上限：移除离当前 slide 较远（靠前）的 slide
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
    video.addEventListener('loadstart', function () { setVideoStatus(slide, '正在加载视频…', true); });
    video.addEventListener('waiting', function () { setVideoStatus(slide, '正在缓冲…', true); });
    video.addEventListener('stalled', function () { setVideoStatus(slide, '网络较慢，正在缓冲…', true); });
    video.addEventListener('loadeddata', function () { setVideoStatus(slide, '', false); });
    video.addEventListener('canplay', function () { setVideoStatus(slide, '', false); });
    video.addEventListener('playing', function () {
      setVideoStatus(slide, '', false);
      var btn = slide.querySelector('.reel-playback-btn');
      if (btn && slide === activeSlide) { btn.hidden = true; }
    });
    video.addEventListener('pause', function () {
      var btn = slide.querySelector('.reel-playback-btn');
      if (btn && slide === activeSlide && !video.ended) { btn.textContent = '点按播放'; btn.setAttribute('aria-label', '播放视频'); btn.hidden = false; }
    });
    video.addEventListener('error', function () { showPlaybackFallback(slide, true); });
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

  // 图集横向滚动时同步点指示器，并把一次手势限制为一张。
  function bindDotSync(track, dots) {
    var touchStart = null;
    var horizontal = false;
    var startScroll = 0;
    var allDots = dots.querySelectorAll('.reel-dot');
    var lastIndex = -1;
    var rafId = 0;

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

    track.addEventListener('scroll', scheduleSync, { passive: true });
    track.addEventListener('touchstart', function (e) {
      if (e.touches.length !== 1) return;
      touchStart = { x: e.touches[0].clientX, y: e.touches[0].clientY };
      startScroll = track.scrollLeft;
      horizontal = false;
    }, { passive: true });
    track.addEventListener('touchmove', function (e) {
      if (!touchStart || e.touches.length !== 1) return;
      var dx = e.touches[0].clientX - touchStart.x;
      var dy = e.touches[0].clientY - touchStart.y;
      if (!horizontal && Math.abs(dx) < 8 && Math.abs(dy) < 8) return;
      if (!horizontal) horizontal = Math.abs(dx) > Math.abs(dy) * 1.15;
      if (!horizontal) return;
      if (e.cancelable) e.preventDefault();
      var maxScroll = Math.max(0, track.scrollWidth - track.clientWidth);
      track.scrollLeft = Math.max(0, Math.min(maxScroll, startScroll - dx));
    }, { passive: false });
    track.addEventListener('touchend', function (e) {
      if (!touchStart) return;
      var dx = e.changedTouches[0].clientX - touchStart.x;
      if (horizontal) {
        if (e.cancelable) e.preventDefault();
        var current = Math.round(startScroll / Math.max(track.clientWidth, 1));
        var direction = Math.abs(dx) > 30 ? (dx < 0 ? 1 : -1) : 0;
        var target = Math.max(0, Math.min(allDots.length - 1, current + direction));
        track.scrollLeft = target * track.clientWidth;
        scheduleSync();
      }
      touchStart = null;
      horizontal = false;
    }, { passive: false });
    track.addEventListener('touchcancel', function () { touchStart = null; horizontal = false; });
  }

  // ── 媒体按邻近窗口分配/释放 src ────────────────────────────────
  function assignSlideMedia(slide) {
    if (!slide) return;

    var video = slide.querySelector('video.reel-video');
    if (video) {
      var videoSrc = video.getAttribute('data-reel-src');
      if (videoSrc && video.getAttribute('src') !== videoSrc) {
        video.muted = reelMuted;
        video.setAttribute('src', videoSrc);
      }
      return;
    }

    var imgs = slide.querySelectorAll('img[data-reel-src]');
    for (var i = 0; i < imgs.length; i++) {
      var imgSrc = imgs[i].getAttribute('data-reel-src');
      if (imgSrc && imgs[i].getAttribute('src') !== imgSrc) {
        imgs[i].setAttribute('src', imgSrc);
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
      if (Math.abs(i - activeIdx) <= 1) assignSlideMedia(slides[i]);
      else releaseSlideMedia(slides[i]);
    }
  }

  // ── IntersectionObserver：进入/离开视口时控制视频 ──────────────
  function ensureObserver() {
    if (reelObserver) return;
    reelObserver = new IntersectionObserver(function (entries) {
      var entering = null;
      entries.forEach(function (entry) {
        var slide = entry.target;
        if (entry.isIntersecting) {
          if (!entering || entry.intersectionRatio >= entering.intersectionRatio) {
            entering = entry;
          }
        } else {
          var leavingVideo = slide.querySelector('video');
          if (leavingVideo) leavingVideo.pause();
        }
      });

      if (!entering) return;

      if (activeSlide && activeSlide !== entering.target) {
        var playback = activeSlide.querySelector('.reel-playback-btn');
        if (playback) {
          if (document.activeElement === playback) closeBtn.focus({ preventScroll: true });
          playback.hidden = true;
        }
      }
      activeSlide = entering.target;
      pauseAllVideos();
      updateMediaWindow();
      playSlideVideo(activeSlide);

      // 距底部 3 条时预加载更多
      maybeLoadMore();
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
    if (!overlay.open || slide !== activeSlide) return;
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
    var playing = video.play();
    if (playing && playing.then) {
      playing.then(function () {
        var btn = slide.querySelector('.reel-playback-btn');
        if (btn) {
          if (document.activeElement === btn) closeBtn.focus({ preventScroll: true });
          btn.hidden = true;
        }
        setVideoStatus(slide, '', false);
      }).catch(function (err) {
        if (err && err.name === 'AbortError') return;
        showPlaybackFallback(slide, !err || err.name !== 'NotAllowedError');
      });
    }
  }

  // ── DOM 就绪后绑定按钮 ─────────────────────────────────────────
  document.addEventListener('DOMContentLoaded', function () {
    initDOMRefs();

    var openBtn = document.getElementById('reel-open-btn');
    if (openBtn) openBtn.addEventListener('click', openReel);
    if (closeBtn) closeBtn.addEventListener('click', closeReel);
    if (muteBtn)  muteBtn.addEventListener('click', toggleMute);

    if (overlay) {
      // 原生 dialog 的关闭（含 Esc / 返回手势 / close()）统一在此清理
      overlay.addEventListener('close', function () {
        if (!overlay.open) cleanupReel();
      });
    }
  });
})();
