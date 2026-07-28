/* ── Reel 模式：仿抖音全屏上下滑动刷内容 ──────────────────────
   依赖 app.js 中的全局函数：fetchJSON、escapeHTML、highlightHashtags
   ──────────────────────────────────────────────────────────── */
(function () {
  'use strict';

  // ── 状态 ──────────────────────────────────────────────────────
  var reelPosts = [];
  var reelLoading = false;
  var reelMuted = true;
  var reelObserver = null;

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

    overlay.classList.add('active');
    closeBtn.classList.add('reel-visible');
    muteBtn.classList.add('reel-visible');
    document.body.style.overflow = 'hidden';

    updateMuteBtn();

    if (reelPosts.length === 0) {
      // 首次打开：加载第一批并渲染
      var placeholder = document.createElement('div');
      placeholder.className = 'reel-loading-slide';
      placeholder.textContent = '加载中...';
      container.appendChild(placeholder);

      fetchMore().then(function (posts) {
        container.removeChild(placeholder);
        if (posts.length === 0) {
          var empty = document.createElement('div');
          empty.className = 'reel-loading-slide';
          empty.textContent = '暂无内容';
          container.appendChild(empty);
          return;
        }
        renderSlides(posts);
      });
    } else {
      // 已有数据，直接回到第一条
      container.scrollTop = 0;
      playVisibleVideo();
    }
  }

  // ── 关闭 Reel ─────────────────────────────────────────────────
  function closeReel() {
    overlay.classList.remove('active');
    closeBtn.classList.remove('reel-visible');
    muteBtn.classList.remove('reel-visible');
    document.body.style.overflow = '';

    // 暂停所有视频
    var videos = container.querySelectorAll('video');
    for (var i = 0; i < videos.length; i++) {
      videos[i].pause();
    }
  }

  // ── 从 API 拉取随机数据 ────────────────────────────────────────
  function fetchMore() {
    if (reelLoading) return Promise.resolve([]);
    reelLoading = true;

    return fetchJSON('/api/random?limit=10')
      .then(function (data) {
        var posts = data.posts || [];
        reelPosts = reelPosts.concat(posts);
        return posts;
      })
      .catch(function (err) {
        console.error('[reel] fetch error:', err);
        return [];
      })
      .finally(function () {
        reelLoading = false;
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

  // 视频 slide
  function buildVideoSlide(slide, post) {
    var media = post.media || [];
    // 取第一个 video 资源
    var videoMedia = null;
    for (var i = 0; i < media.length; i++) {
      if (media[i].type === 'video') { videoMedia = media[i]; break; }
    }
    if (!videoMedia) return;

    var video = document.createElement('video');
    video.className = 'reel-video';
    video.src = videoMedia.url || '';
    video.muted = reelMuted;
    video.playsInline = true;
    video.setAttribute('playsinline', '');
    video.setAttribute('webkit-playsinline', '');
    video.loop = true;
    video.preload = 'auto';

    slide.appendChild(video);
    slide.dataset.type = 'video';
  }

  // 图集 slide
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
      img.src = m.url || '';
      img.alt = '';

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
    for (var i = 0; i < count; i++) {
      var dot = document.createElement('div');
      dot.className = 'reel-dot' + (i === 0 ? ' active' : '');
      wrap.appendChild(dot);
    }
    return wrap;
  }

  // 图集横向滚动时同步点指示器
  function bindDotSync(track, dots) {
    track.addEventListener('scroll', function () {
      var idx = Math.round(track.scrollLeft / track.clientWidth);
      var allDots = dots.querySelectorAll('.reel-dot');
      for (var i = 0; i < allDots.length; i++) {
        allDots[i].classList.toggle('active', i === idx);
      }
    }, { passive: true });
  }

  // ── IntersectionObserver：进入/离开视口时控制视频 ──────────────
  function ensureObserver() {
    if (reelObserver) return;
    reelObserver = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        var slide = entry.target;
        if (entry.isIntersecting) {
          // 暂停其他所有视频
          pauseAllVideos();
          // 播放当前 slide 视频
          var video = slide.querySelector('video');
          if (video) {
            video.muted = reelMuted;
            video.play().catch(function () {});
          }
          // 距底部 3 条时预加载更多
          var slides = container.querySelectorAll('.reel-slide');
          var idx = Array.prototype.indexOf.call(slides, slide);
          if (idx >= slides.length - 3) {
            fetchMore().then(function (posts) {
              if (posts.length) renderSlides(posts);
            });
          }
        } else {
          // 离开视口：暂停该 slide 的视频
          var video = slide.querySelector('video');
          if (video) video.pause();
        }
      });
    }, { threshold: 0.6, root: container });
  }

  // ── 静音切换 ──────────────────────────────────────────────────
  function toggleMute() {
    reelMuted = !reelMuted;
    var videos = container.querySelectorAll('video');
    for (var i = 0; i < videos.length; i++) {
      videos[i].muted = reelMuted;
    }
    updateMuteBtn();
  }

  function updateMuteBtn() {
    if (!muteBtn) return;
    muteBtn.textContent = reelMuted ? '\uD83D\uDD07' : '\uD83D\uDD0A';
    muteBtn.title = reelMuted ? '取消静音' : '静音';
  }

  // ── 工具 ──────────────────────────────────────────────────────
  function pauseAllVideos() {
    var videos = container.querySelectorAll('video');
    for (var i = 0; i < videos.length; i++) {
      if (!videos[i].paused) videos[i].pause();
    }
  }

  function playVisibleVideo() {
    var slides = container.querySelectorAll('.reel-slide');
    for (var i = 0; i < slides.length; i++) {
      var rect = slides[i].getBoundingClientRect();
      if (rect.top >= 0 && rect.bottom <= window.innerHeight) {
        var video = slides[i].querySelector('video');
        if (video) { video.muted = reelMuted; video.play().catch(function () {}); }
        break;
      }
    }
  }

  // ── 键盘 ESC 关闭 ─────────────────────────────────────────────
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape' && overlay && overlay.classList.contains('active')) {
      closeReel();
    }
  });

  // ── DOM 就绪后绑定按钮 ─────────────────────────────────────────
  document.addEventListener('DOMContentLoaded', function () {
    initDOMRefs();

    var openBtn = document.getElementById('reel-open-btn');
    if (openBtn) openBtn.addEventListener('click', openReel);
    if (closeBtn) closeBtn.addEventListener('click', closeReel);
    if (muteBtn)  muteBtn.addEventListener('click', toggleMute);
  });
})();
