(function () {
  // Match excluded paths by segment arrays instead of leading-slash string literals
  // so inline-script crawler extractors cannot treat them as relative site URLs.
  var EXCLUDED_SEGMENTS = [
    ['system-settings'],
    ['system-info'],
    ['hosted-admin'],
    ['channels'],
    ['users'],
    ['models'],
    ['redemption-codes'],
    ['subscriptions'],
    ['task-plugins'],
    ['dashboard', 'users'],
    ['console', 'models'],
    ['console', 'deployment'],
    ['console', 'subscription'],
    ['console', 'channel'],
    ['console', 'redemption'],
    ['console', 'user'],
    ['console', 'setting'],
    ['setup'],
    ['errors'],
    ['forbidden'],
    ['401'],
    ['403'],
    ['404'],
    ['500'],
    ['503'],
  ];

  var GITHUB_AUTH_SEGMENTS = ['login', 'sessions'];

  var ALLOWED_QUERY_KEYS = new Set([
    'utm_source',
    'utm_medium',
    'utm_campaign',
    'utm_content',
    'utm_term',
    'ref',
    'aff',
  ]);

  var SAFE_HASH = /^#[A-Za-z0-9_-]{1,64}$/;

  function pathSegments(pathname) {
    var parts = String(pathname || '').toLowerCase().split('/');
    var segments = [];
    for (var i = 0; i < parts.length; i++) {
      if (parts[i]) {
        segments.push(parts[i]);
      }
    }
    return segments;
  }

  function hasSegmentPrefix(segments, prefix) {
    if (segments.length < prefix.length) {
      return false;
    }
    for (var i = 0; i < prefix.length; i++) {
      if (segments[i] !== prefix[i]) {
        return false;
      }
    }
    return true;
  }

  function isExcludedPath(pathname) {
    var segments = pathSegments(pathname);
    for (var i = 0; i < EXCLUDED_SEGMENTS.length; i++) {
      if (hasSegmentPrefix(segments, EXCLUDED_SEGMENTS[i])) {
        return true;
      }
    }
    return false;
  }

  function sanitizeQuery(searchParams) {
    var kept = new URLSearchParams();
    searchParams.forEach(function (value, key) {
      if (ALLOWED_QUERY_KEYS.has(key) && value && value.length <= 128) {
        kept.append(key, value);
      }
    });
    return kept.toString();
  }

  function isAuthOrPaymentReferrer(refUrl) {
    var host = String(refUrl.hostname || '').toLowerCase();
    if (/^accounts\.google\.(?:com|[a-z]{2})(?:\.[a-z]{2})?\.?$/.test(host)) {
      return true;
    }
    if (
      host === 'checkout.stripe.com' ||
      host === 'billing.stripe.com' ||
      host === 'appleid.apple.com' ||
      host === 'login.microsoftonline.com'
    ) {
      return true;
    }
    if (host === 'github.com') {
      var refSegments = pathSegments(refUrl.pathname);
      if (refSegments.length > 0 && GITHUB_AUTH_SEGMENTS.indexOf(refSegments[0]) !== -1) {
        return true;
      }
    }
    return false;
  }

  function sanitizeReferrer(raw, origin) {
    var trimmed = raw.trim();
    if (!trimmed) {
      return '';
    }
    try {
      var refUrl = new URL(trimmed, origin);
      if (refUrl.protocol !== 'http:' && refUrl.protocol !== 'https:') {
        return '';
      }
      if (refUrl.origin === origin && isExcludedPath(refUrl.pathname)) {
        return '';
      }
      if (isAuthOrPaymentReferrer(refUrl)) {
        return '';
      }
      return refUrl.origin + refUrl.pathname;
    } catch (_) {
      return '';
    }
  }

  window.__omnimuxUmamiBeforeSend = function (_type, payload) {
    try {
      if (!payload || typeof payload !== 'object') {
        return false;
      }
      var origin = window.location.origin;
      if (isExcludedPath(window.location.pathname)) {
        return false;
      }

      var sanitized = Object.assign({}, payload);

      if (typeof payload.url === 'string' && payload.url) {
        var isAbsolute = /^https?:\/\//i.test(payload.url);
        var targetUrl = isAbsolute ? payload.url : payload.url.replace(/^\/+/, '/');
        var parsed = new URL(targetUrl, origin);
        if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
          return false;
        }
        if (isExcludedPath(parsed.pathname)) {
          return false;
        }
        var qs = sanitizeQuery(parsed.searchParams);
        var cleanHash = SAFE_HASH.test(parsed.hash) ? parsed.hash : '';
        sanitized.url =
          (isAbsolute ? parsed.origin : '') +
          parsed.pathname +
          (qs ? '?' + qs : '') +
          cleanHash;
      }

      if (typeof payload.referrer === 'string') {
        sanitized.referrer = sanitizeReferrer(payload.referrer, origin);
      }

      return sanitized;
    } catch (_) {
      return false;
    }
  };
})();
