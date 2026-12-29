/* Shared media lifecycle helpers used by Reel and Lightbox. */
(function (global) {
  'use strict';

  function setStatus(status, message, visible) {
    if (!status) return;
    status.textContent = message || '';
    status.hidden = !visible;
  }

  function bindStatus(video, status, onError, options) {
    if (!video || !status) return;
    options = options || {};
    var firstFrameReady = !options.waitForFrame;
    function hideWhenReady() {
      if (firstFrameReady) setStatus(status, '', false);
    }
    function markFirstFrame() {
      firstFrameReady = true;
      setStatus(status, '', false);
    }
    video.addEventListener('loadstart', function () {
      firstFrameReady = !options.waitForFrame;
      setStatus(status, '正在加载视频…', true);
    });
    video.addEventListener('waiting', function () {
      setStatus(status, '正在缓冲…', true);
    });
    video.addEventListener('stalled', function () {
      setStatus(status, '网络较慢，正在缓冲…', true);
    });
    video.addEventListener('loadeddata', function () {
      if (options.externalFrame) return;
      if (options.waitForFrame && typeof video.requestVideoFrameCallback === 'function') {
        setStatus(status, '正在显示首帧…', true);
        video.requestVideoFrameCallback(markFirstFrame);
      } else {
        markFirstFrame();
      }
    });
    video.addEventListener('canplay', hideWhenReady);
    video.addEventListener('playing', hideWhenReady);
    video.addEventListener('error', function () {
      setStatus(status, '视频加载失败，请重试', true);
      if (onError) onError();
    });
    return markFirstFrame;
  }

  function safePlay(video) {
    try {
      return video.play();
    } catch (err) {
      return Promise.reject(err);
    }
  }

  global.MediaRuntime = {
    setStatus: setStatus,
    bindStatus: bindStatus,
    safePlay: safePlay
  };
})(window);
