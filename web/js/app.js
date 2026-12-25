// Shared Reel API and text helpers. Ordinary waterfall/list rendering was removed.
async function fetchJSON(url, options) {
  var res = await fetch(url, options);
  if (!res.ok) {
    var error = new Error('HTTP ' + res.status);
    error.status = res.status;
    throw error;
  }
  return res.json();
}

function escapeHTML(s) {
  if (!s) return '';
  return String(s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function listErrorMessage(err) {
  if (err instanceof TypeError) return '请检查网络连接后重试。';
  if (err && err.status === 404) return '找不到请求的内容，请返回重试。';
  return '暂时无法加载，请稍后重试。';
}

function highlightHashtags(text) {
  if (text == null || String(text).trim() === '') {
    return '<span class="no-description">（无描述）</span>';
  }
  var out = String(text)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
  return out.replace(
    /(#[\w\u4e00-\u9fff\u3040-\u309f\u30a0-\u30ff\uac00-\ud7af]+)/g,
    '<span class="hashtag">$1</span>'
  );
}
