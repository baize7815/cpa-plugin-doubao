/*
 * 豆包签到抓包脚本 —— 粘到 doubao.com 的浏览器 Console 里，然后正常点一次「签到」。
 *
 * 它只做一件事：临时监听页面发出的 fetch / XHR，把命中签到关键词的请求原样打印出来。
 * 不修改任何数据、不上传任何东西，刷新页面即失效。
 *
 * 用法：
 *   1. 浏览器打开 https://www.doubao.com 并确认已登录
 *   2. F12 → Console 面板；若提示 "Don't paste code"，先手打 allow pasting 回车
 *   3. 全选复制本文件内容，粘贴进 Console，回车
 *   4. 回到页面点一次「签到」
 *   5. 复制 Console 打印的配置，填进 config.yaml
 *
 * 脚本不会打印 Cookie —— 那等同于你的登录态，别截图别外传。
 */
(function () {
  if (window.__doubaoCaptured) {
    console.warn('[doubao] 已经在监听中，请直接去点「签到」。');
    return;
  }
  window.__doubaoCaptured = [];

  // 命中规则：宁可放宽也别漏。改宽就直接换成 /./ 记录全部请求。
  var PATTERN = /checkin|check-in|sign|signin|daily|task|reward|credit|quota|activity|claim|receive/i;

  function headersToObject(headers) {
    var out = {};
    if (!headers) return out;
    try {
      if (headers.forEach) {
        headers.forEach(function (v, k) { out[k] = v; });
        return out;
      }
    } catch (e) { /* fall through */ }
    if (Array.isArray(headers)) {
      headers.forEach(function (pair) { if (pair && pair.length === 2) out[pair[0]] = pair[1]; });
    }
    return out;
  }

  // 只挑出配置需要的请求头，Cookie 一律不打印。
  var INTERESTING = /^(content-type|referer|x-csrf-token|x-csrftoken|x-token|x-tt-logid|x-request-id|accept)$/i;

  function pickHeaders(obj) {
    var out = {};
    Object.keys(obj || {}).forEach(function (k) {
      if (INTERESTING.test(k)) out[k] = obj[k];
    });
    return out;
  }

  function bodyToString(body) {
    if (body == null) return '';
    if (typeof body === 'string') return body;
    try {
      if (body instanceof URLSearchParams) return body.toString();
      if (body instanceof FormData) {
        var parts = [];
        body.forEach(function (v, k) { parts.push(k + '=' + v); });
        return parts.join('&');
      }
      return String(body);
    } catch (e) {
      return '';
    }
  }

  function report(entry) {
    window.__doubaoCaptured.push(entry);
    console.clear();
    console.log('%c[doubao] 抓到一条签到相关请求', 'color:#4f8cff;font-weight:bold');
    console.log('');
    console.log('%c① 填进 config.yaml 的配置：', 'font-weight:bold');
    console.log('checkin_url: "' + entry.url + '"');
    console.log('checkin_method: ' + entry.method);
    console.log('checkin_body: ' + JSON.stringify(entry.body));
    console.log('extra_headers: ' + JSON.stringify(entry.headers));
    console.log('');
    console.log('%c② 接口原始响应（用来确认成功关键词）：', 'font-weight:bold');
    console.log(entry.response || '(尚未返回)');
    console.log('');
    console.log('%cCookie 未打印。取法：Network 面板 → 任一请求 → Request Headers → Cookie → Copy value',
      'color:#fbbf24');
    console.log('%c全部记录在 window.__doubaoCaptured', 'color:#8b96ab');
  }

  // 劫持 fetch
  var originalFetch = window.fetch;
  if (typeof originalFetch === 'function') {
    window.fetch = function (input, init) {
      var url = '';
      var method = 'GET';
      var reqHeaders = {};
      var body = '';

      try {
        if (typeof input === 'string') {
          url = input;
        } else if (input && input.url) {
          url = input.url;
          method = input.method || 'GET';
          reqHeaders = headersToObject(input.headers);
        }
        if (init) {
          if (init.method) method = init.method;
          if (init.headers) reqHeaders = Object.assign({}, reqHeaders, headersToObject(init.headers));
          if (init.body != null) body = bodyToString(init.body);
        }
      } catch (e) { /* ignore */ }

      var absolute = url;
      try { absolute = new URL(url, location.origin).href; } catch (e) { /* ignore */ }

      var matched = PATTERN.test(absolute);
      var entry = matched ? {
        url: absolute,
        method: String(method).toUpperCase(),
        body: body,
        headers: pickHeaders(reqHeaders),
        response: ''
      } : null;

      var p = originalFetch.apply(this, arguments);

      if (entry) {
        report(entry);
        p.then(function (resp) {
          resp.clone().text().then(function (text) {
            entry.response = text;
            console.log('%c[doubao] 响应已更新：', 'color:#34d399', text);
          }).catch(function () {});
        }).catch(function () {});
      }
      return p;
    };
  }

  // 劫持 XMLHttpRequest
  var OriginalXHR = window.XMLHttpRequest;
  if (OriginalXHR) {
    var proto = OriginalXHR.prototype;
    var originalOpen = proto.open;
    var originalSend = proto.send;
    var originalSetHeader = proto.setRequestHeader;

    proto.open = function (method, url) {
      this.__dbMethod = String(method || 'GET').toUpperCase();
      try {
        this.__dbUrl = new URL(url, location.origin).href;
      } catch (e) {
        this.__dbUrl = String(url || '');
      }
      this.__dbHeaders = {};
      return originalOpen.apply(this, arguments);
    };

    proto.setRequestHeader = function (k, v) {
      if (this.__dbHeaders) this.__dbHeaders[k] = v;
      return originalSetHeader.apply(this, arguments);
    };

    proto.send = function (body) {
      var self = this;
      if (PATTERN.test(this.__dbUrl || '')) {
        var entry = {
          url: this.__dbUrl,
          method: this.__dbMethod,
          body: bodyToString(body),
          headers: pickHeaders(this.__dbHeaders),
          response: ''
        };
        report(entry);
        this.addEventListener('load', function () {
          entry.response = self.responseText || '';
          console.log('%c[doubao] 响应已更新：', 'color:#34d399', entry.response);
        });
      }
      return originalSend.apply(this, arguments);
    };
  }

  console.log('%c[doubao] 已开始监听，请回到页面点一下「签到」…',
    'color:#34d399;font-weight:bold;font-size:14px');
})();
