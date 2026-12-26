var et, H, wn, ye, $t, Cn, Tn, pt, $e, Pe, Sn, Bt, wt, Ct, je = {}, Qe = [], Wn = /acit|ex(?:s|g|n|p|$)|rph|grid|ows|mnc|ntw|ine[ch]|zoo|^ord|itera/i, tt = Array.isArray;
function ge(t, n) {
  for (var e in n) t[e] = n[e];
  return t;
}
function xt(t) {
  t && t.parentNode && t.parentNode.removeChild(t);
}
function zn(t, n, e) {
  var o, s, l, p = {};
  for (l in n) l == "key" ? o = n[l] : l == "ref" ? s = n[l] : p[l] = n[l];
  if (arguments.length > 2 && (p.children = arguments.length > 3 ? et.call(arguments, 2) : e), typeof t == "function" && t.defaultProps != null) for (l in t.defaultProps) p[l] === void 0 && (p[l] = t.defaultProps[l]);
  return Ue(t, p, o, s, null);
}
function Ue(t, n, e, o, s) {
  var l = { type: t, props: n, key: e, ref: o, __k: null, __: null, __b: 0, __e: null, __c: null, constructor: void 0, __v: s ?? ++wn, __i: -1, __u: 0 };
  return s == null && H.vnode != null && H.vnode(l), l;
}
function ke(t) {
  return t.children;
}
function Ge(t, n) {
  this.props = t, this.context = n;
}
function Se(t, n) {
  if (n == null) return t.__ ? Se(t.__, t.__i + 1) : null;
  for (var e; n < t.__k.length; n++) if ((e = t.__k[n]) != null && e.__e != null) return e.__e;
  return typeof t.type == "function" ? Se(t) : null;
}
function Vn(t) {
  if (t.__P && t.__d) {
    var n = t.__v, e = n.__e, o = [], s = [], l = ge({}, n);
    l.__v = n.__v + 1, H.vnode && H.vnode(l), Et(t.__P, l, n, t.__n, t.__P.namespaceURI, 32 & n.__u ? [e] : null, o, e ?? Se(n), !!(32 & n.__u), s), l.__v = n.__v, l.__.__k[l.__i] = l, Ln(o, l, s), n.__e = n.__ = null, l.__e != e && _n(l);
  }
}
function _n(t) {
  if ((t = t.__) != null && t.__c != null) return t.__e = t.__c.base = null, t.__k.some(function(n) {
    if (n != null && n.__e != null) return t.__e = t.__c.base = n.__e;
  }), _n(t);
}
function Ut(t) {
  (!t.__d && (t.__d = !0) && ye.push(t) && !Ye.__r++ || $t != H.debounceRendering) && (($t = H.debounceRendering) || Cn)(Ye);
}
function Ye() {
  try {
    for (var t, n = 1; ye.length; ) ye.length > n && ye.sort(Tn), t = ye.shift(), n = ye.length, Vn(t);
  } finally {
    ye.length = Ye.__r = 0;
  }
}
function Bn(t, n, e, o, s, l, p, f, y, h, k) {
  var S, d, m, w, B, c, x = o && o.__k || Qe, T = n.length;
  for (y = jn(e, n, x, y, T), S = 0; S < T; S++) (m = e.__k[S]) != null && (d = m.__i != -1 && x[m.__i] || je, m.__i = S, c = Et(t, m, d, s, l, p, f, y, h, k), w = m.__e, m.ref && d.ref != m.ref && (d.ref && Lt(d.ref, null, m), k.push(m.ref, m.__c || w, m)), B == null && w != null && (B = w), 4 & m.__u ? (y = xn(m, y, t), d.__e && (d.__e = null)) : typeof m.type == "function" && c !== void 0 ? y = c : w && (y = w.nextSibling), m.__u &= -7);
  return e.__e = B, y;
}
function jn(t, n, e, o, s) {
  var l, p, f, y, h, k = e.length, S = k, d = 0;
  for (t.__k = new Array(s), l = 0; l < s; l++) (p = n[l]) != null && typeof p != "boolean" && typeof p != "function" ? (typeof p == "string" || typeof p == "number" || typeof p == "bigint" || p.constructor == String ? p = t.__k[l] = Ue(null, p, null, null, null) : tt(p) ? p = t.__k[l] = Ue(ke, { children: p }, null, null, null) : p.constructor === void 0 && p.__b > 0 ? p = t.__k[l] = Ue(p.type, p.props, p.key, p.ref ? p.ref : null, p.__v) : t.__k[l] = p, y = l + d, p.__ = t, p.__b = t.__b + 1, f = null, (h = p.__i = Qn(p, e, y, S)) != -1 && (S--, (f = e[h]) && (f.__u |= 2)), f == null || f.__v == null ? (h == -1 && (s > k ? d-- : s < k && d++), typeof p.type != "function" && (p.__u |= 4)) : h != y && (h == y - 1 ? d-- : h == y + 1 ? d++ : (h > y ? d-- : d++, p.__u |= 4))) : t.__k[l] = null;
  if (S) for (l = 0; l < k; l++) (f = e[l]) != null && (2 & f.__u) == 0 && (f.__e == o && (o = Se(f)), In(f, f));
  return o;
}
function xn(t, n, e) {
  var o, s;
  if (typeof t.type == "function") {
    for (o = t.__k, s = 0; o && s < o.length; s++) o[s] && (o[s].__ = t, n = xn(o[s], n, e));
    return n;
  }
  t.__e != n && (n && t.type && !n.parentNode && (n = Se(t)), n = e.insertBefore(t.__e, n || null));
  do
    n = n && n.nextSibling;
  while (n != null && n.nodeType == 8);
  return n;
}
function Qn(t, n, e, o) {
  var s, l, p, f = t.key, y = t.type, h = n[e], k = h != null && (2 & h.__u) == 0;
  if (h === null && f == null || k && f == h.key && y == h.type) return e;
  if (o > (k ? 1 : 0)) {
    for (s = e - 1, l = e + 1; s >= 0 || l < n.length; ) if ((h = n[p = s >= 0 ? s-- : l++]) != null && (2 & h.__u) == 0 && f == h.key && y == h.type) return p;
  }
  return -1;
}
function Gt(t, n, e) {
  n[0] == "-" ? t.setProperty(n, e ?? "") : t[n] = e == null ? "" : typeof e != "number" || Wn.test(n) ? e : e + "px";
}
function Ke(t, n, e, o, s) {
  var l, p;
  e: if (n == "style") if (typeof e == "string") t.style.cssText = e;
  else {
    if (typeof o == "string" && (t.style.cssText = o = ""), o) for (n in o) e && n in e || Gt(t.style, n, "");
    if (e) for (n in e) o && e[n] == o[n] || Gt(t.style, n, e[n]);
  }
  else if (n[0] == "o" && n[1] == "n") l = n != (n = n.replace(Sn, "$1")), p = n.toLowerCase(), n = p in t || n == "onFocusOut" || n == "onFocusIn" ? p.slice(2) : n.slice(2), t.l || (t.l = {}), t.l[n + l] = e, e ? o ? e[Pe] = o[Pe] : (e[Pe] = Bt, t.addEventListener(n, l ? Ct : wt, l)) : t.removeEventListener(n, l ? Ct : wt, l);
  else {
    if (s == "http://www.w3.org/2000/svg") n = n.replace(/xlink(H|:h)/, "h").replace(/sName$/, "s");
    else if (n != "width" && n != "height" && n != "href" && n != "list" && n != "form" && n != "tabIndex" && n != "download" && n != "rowSpan" && n != "colSpan" && n != "role" && n != "popover" && n in t) try {
      t[n] = e ?? "";
      break e;
    } catch {
    }
    typeof e == "function" || (e == null || e === !1 && n[4] != "-" ? t.removeAttribute(n) : t.setAttribute(n, n == "popover" && e == 1 ? "" : e));
  }
}
function Wt(t) {
  return function(n) {
    if (this.l) {
      var e = this.l[n.type + t];
      if (n[$e] == null) n[$e] = Bt++;
      else if (n[$e] < e[Pe]) return;
      return e(H.event ? H.event(n) : n);
    }
  };
}
function Et(t, n, e, o, s, l, p, f, y, h) {
  var k, S, d, m, w, B, c, x, T, P, M, q, I, z, N, G, A = n.type;
  if (n.constructor !== void 0) return null;
  128 & e.__u && (y = !!(32 & e.__u), l = [f = n.__e = e.__e]), (k = H.__b) && k(n);
  e: if (typeof A == "function") {
    S = p.length;
    try {
      if (T = n.props, P = A.prototype && A.prototype.render, M = (k = A.contextType) && o[k.__c], q = k ? M ? M.props.value : k.__ : o, e.__c ? x = (d = n.__c = e.__c).__ = d.__E : (P ? n.__c = d = new A(T, q) : (n.__c = d = new Ge(T, q), d.constructor = A, d.render = Jn), M && M.sub(d), d.state || (d.state = {}), d.__n = o, m = d.__d = !0, d.__h = [], d._sb = []), P && d.__s == null && (d.__s = d.state), P && A.getDerivedStateFromProps != null && (d.__s == d.state && (d.__s = ge({}, d.__s)), ge(d.__s, A.getDerivedStateFromProps(T, d.__s))), w = d.props, B = d.state, d.__v = n, m) P && A.getDerivedStateFromProps == null && d.componentWillMount != null && d.componentWillMount(), P && d.componentDidMount != null && d.__h.push(d.componentDidMount);
      else {
        if (P && A.getDerivedStateFromProps == null && T !== w && d.componentWillReceiveProps != null && d.componentWillReceiveProps(T, q), n.__v == e.__v || !d.__e && d.shouldComponentUpdate != null && d.shouldComponentUpdate(T, d.__s, q) === !1) {
          n.__v != e.__v && (d.props = T, d.state = d.__s, d.__d = !1), n.__e = e.__e, n.__k = e.__k, n.__k.some(function(b) {
            b && (b.__ = n);
          }), Qe.push.apply(d.__h, d._sb), d._sb = [], d.__h.length && p.push(d), f = Se(e);
          break e;
        }
        d.componentWillUpdate != null && d.componentWillUpdate(T, d.__s, q), P && d.componentDidUpdate != null && d.__h.push(function() {
          d.componentDidUpdate(w, B, c);
        });
      }
      if (d.context = q, d.props = T, d.__P = t, d.__e = !1, I = H.__r, z = 0, P) d.state = d.__s, d.__d = !1, I && I(n), k = d.render(d.props, d.state, d.context), Qe.push.apply(d.__h, d._sb), d._sb = [];
      else do
        d.__d = !1, I && I(n), k = d.render(d.props, d.state, d.context), d.state = d.__s;
      while (d.__d && ++z < 25);
      d.state = d.__s, d.getChildContext != null && (o = ge(ge({}, o), d.getChildContext())), P && !m && d.getSnapshotBeforeUpdate != null && (c = d.getSnapshotBeforeUpdate(w, B)), N = k != null && k.type === ke && k.key == null ? Mn(k.props.children) : k, f = Bn(t, tt(N) ? N : [N], n, e, o, s, l, p, f, y, h), d.base = n.__e, n.__u &= -161, d.__h.length && p.push(d), x && (d.__E = d.__ = null);
    } catch (b) {
      if (p.length = S, n.__v = null, y || l != null) {
        if (b.then) {
          for (n.__u |= y ? 160 : 128; f && f.nodeType == 8 && f.nextSibling; ) f = f.nextSibling;
          l != null && (l[l.indexOf(f)] = null), n.__e = f;
        } else if (l != null) for (G = l.length; G--; ) xt(l[G]);
      } else n.__e = e.__e;
      n.__k == null && (n.__k = e.__k || []), b.then || En(n), H.__e(b, n, e);
    }
  } else l == null && n.__v == e.__v ? (n.__k = e.__k, n.__e = e.__e) : f = n.__e = Yn(e.__e, n, e, o, s, l, p, y, h);
  return (k = H.diffed) && k(n), 128 & n.__u ? void 0 : f;
}
function En(t) {
  t && (t.__c && (t.__c.__e = !0), t.__k && t.__k.some(En));
}
function Ln(t, n, e) {
  for (var o = 0; o < e.length; o++) Lt(e[o], e[++o], e[++o]);
  H.__c && H.__c(n, t), t.some(function(s) {
    try {
      t = s.__h, s.__h = [], t.some(function(l) {
        l.call(s);
      });
    } catch (l) {
      H.__e(l, s.__v);
    }
  });
}
function Mn(t) {
  return typeof t != "object" || t == null || t.__b > 0 ? t : tt(t) ? t.map(Mn) : t.constructor !== void 0 ? null : ge({}, t);
}
function Yn(t, n, e, o, s, l, p, f, y) {
  var h, k, S, d, m, w, B, c = e.props || je, x = n.props, T = n.type;
  if (T == "svg" ? s = "http://www.w3.org/2000/svg" : T == "math" ? s = "http://www.w3.org/1998/Math/MathML" : s || (s = "http://www.w3.org/1999/xhtml"), l != null) {
    for (h = 0; h < l.length; h++) if ((m = l[h]) && "setAttribute" in m == !!T && (T ? m.localName == T : m.nodeType == 3)) {
      t = m, l[h] = null;
      break;
    }
  }
  if (t == null) {
    if (T == null) return document.createTextNode(x);
    t = document.createElementNS(s, T, x.is && x), f && (H.__m && H.__m(n, l), f = !1), l = null;
  }
  if (T == null) c === x || f && t.data == x || (t.data = x);
  else {
    if (l = T == "textarea" && x.defaultValue != null ? null : l && et.call(t.childNodes), !f && l != null) for (c = {}, h = 0; h < t.attributes.length; h++) c[(m = t.attributes[h]).name] = m.value;
    for (h in c) m = c[h], h == "dangerouslySetInnerHTML" ? S = m : h == "children" || h in x || h == "value" && "defaultValue" in x || h == "checked" && "defaultChecked" in x || Ke(t, h, null, m, s);
    for (h in x) m = x[h], h == "children" ? d = m : h == "dangerouslySetInnerHTML" ? k = m : h == "value" ? w = m : h == "checked" ? B = m : f && typeof m != "function" || c[h] === m || Ke(t, h, m, c[h], s);
    if (k) f || S && (k.__html == S.__html || k.__html == t.innerHTML) || (t.innerHTML = k.__html), n.__k = [];
    else if (S && (t.innerHTML = ""), Bn(n.type == "template" ? t.content : t, tt(d) ? d : [d], n, e, o, T == "foreignObject" ? "http://www.w3.org/1999/xhtml" : s, l, p, l ? l[0] : e.__k && Se(e, 0), f, y), l != null) for (h = l.length; h--; ) xt(l[h]);
    f && T != "textarea" || (h = "value", T == "progress" && w == null ? t.removeAttribute("value") : w != null && (w !== t[h] || T == "progress" && !w || T == "option" && w != c[h]) && Ke(t, h, w, c[h], s), h = "checked", B != null && B != t[h] && Ke(t, h, B, c[h], s));
  }
  return t;
}
function Lt(t, n, e) {
  try {
    if (typeof t == "function") {
      var o = typeof t.__u == "function";
      o && t.__u(), o && n == null || (t.__u = t(n));
    } else t.current = n;
  } catch (s) {
    H.__e(s, e);
  }
}
function In(t, n, e) {
  var o, s;
  if (H.unmount && H.unmount(t), (o = t.ref) && (o.current && o.current != t.__e || Lt(o, null, n)), (o = t.__c) != null) {
    if (o.componentWillUnmount) try {
      o.componentWillUnmount();
    } catch (l) {
      H.__e(l, n);
    }
    o.base = o.__P = o.__n = null;
  }
  if (o = t.__k) for (s = 0; s < o.length; s++) o[s] && In(o[s], n, e || typeof t.type != "function");
  e || xt(t.__e), t.__c = t.__ = t.__e = void 0;
}
function Jn(t, n, e) {
  return this.constructor(t, e);
}
function Zn(t, n, e) {
  var o, s, l, p;
  n == document && (n = document.documentElement), H.__ && H.__(t, n), s = (o = !1) ? null : n.__k, l = [], p = [], Et(n, t = n.__k = zn(ke, null, [t]), s || je, je, n.namespaceURI, s ? null : n.firstChild ? et.call(n.childNodes) : null, l, s ? s.__e : n.firstChild, o, p), Ln(l, t, p), t.props.children = null;
}
et = Qe.slice, H = { __e: function(t, n, e, o) {
  for (var s, l, p; n = n.__; ) if ((s = n.__c) && !s.__) try {
    if ((l = s.constructor) && l.getDerivedStateFromError != null && (s.setState(l.getDerivedStateFromError(t)), p = s.__d), s.componentDidCatch != null && (s.componentDidCatch(t, o || {}), p = s.__d), p) return s.__E = s;
  } catch (f) {
    t = f;
  }
  throw t;
} }, wn = 0, Ge.prototype.setState = function(t, n) {
  var e;
  e = this.__s != null && this.__s != this.state ? this.__s : this.__s = ge({}, this.state), typeof t == "function" && (t = t(ge({}, e), this.props)), t && ge(e, t), t != null && this.__v && (n && this._sb.push(n), Ut(this));
}, Ge.prototype.forceUpdate = function(t) {
  this.__v && (this.__e = !0, t && this.__h.push(t), Ut(this));
}, Ge.prototype.render = ke, ye = [], Cn = typeof Promise == "function" ? Promise.prototype.then.bind(Promise.resolve()) : setTimeout, Tn = function(t, n) {
  return t.__v.__b - n.__v.__b;
}, Ye.__r = 0, pt = Math.random().toString(8), $e = "__d" + pt, Pe = "__a" + pt, Sn = /(PointerCapture)$|Capture$/i, Bt = 0, wt = Wt(!1), Ct = Wt(!0);
var Xn = 0;
function a(t, n, e, o, s, l) {
  n || (n = {});
  var p, f, y = n;
  if ("ref" in y) for (f in y = {}, n) f == "ref" ? p = n[f] : y[f] = n[f];
  var h = { type: t, props: y, key: e, ref: p, __k: null, __: null, __b: 0, __e: null, __c: null, constructor: void 0, __v: --Xn, __i: -1, __u: 0, __source: s, __self: l };
  if (typeof t == "function" && (p = t.defaultProps)) for (f in p) y[f] === void 0 && (y[f] = p[f]);
  return H.vnode && H.vnode(h), h;
}
class ea extends Error {
  constructor(n, e, o, s) {
    super(o), this.name = "ApiClientError", this.status = n, this.path = e, this.body = s;
  }
}
class Fn {
  constructor(n = {}) {
    this.locationSearch = n.locationSearch, this.doc = n.doc !== void 0 ? n.doc : typeof document < "u" ? document : null, this.explicitSidecarFetch = n.sidecarFetch, this.explicitFetchImpl = n.fetchImpl, this.pollIntervalMs = n.pollIntervalMs ?? 1500;
  }
  getSearchString() {
    return this.locationSearch !== void 0 ? this.locationSearch : typeof window < "u" && window.location ? window.location.search ?? "" : "";
  }
  getSidecarFetch() {
    if (this.explicitSidecarFetch !== void 0)
      return this.explicitSidecarFetch ?? void 0;
    if (typeof window < "u" && typeof window.sidecar?.fetch == "function")
      return window.sidecar.fetch.bind(window.sidecar);
  }
  getFetchImpl() {
    return this.explicitFetchImpl ? this.explicitFetchImpl : globalThis.fetch.bind(globalThis);
  }
  getSidecarToken() {
    try {
      return new URLSearchParams(this.getSearchString()).get("token") ?? "";
    } catch {
      return "";
    }
  }
  getCsrfToken() {
    return this.doc?.querySelector('meta[name="agy-dart-token"]')?.getAttribute("content") ?? "";
  }
  detectMode() {
    return this.getSidecarFetch() || this.getSidecarToken() ? "sidecar-app" : "standalone";
  }
  async raw(n, e = {}) {
    const o = new Headers(e.headers ?? {}), s = this.getSidecarToken(), l = this.getCsrfToken();
    s && !o.has("X-Sidecar-Token") && o.set("X-Sidecar-Token", s), l && !o.has("X-Agy-Dart-Token") && o.set("X-Agy-Dart-Token", l);
    const p = (e.method ?? "GET").toUpperCase();
    let f = e.body;
    p === "POST" && (o.has("Content-Type") || o.set("Content-Type", "application/json"), f === void 0 && (f = "{}"));
    const y = { ...e, method: p, headers: o };
    f !== void 0 && (y.body = f);
    const h = this.getSidecarFetch();
    return h ? h(n, y) : this.getFetchImpl()(n, y);
  }
  async request(n, e, o = {}) {
    const s = await this.raw(n, {
      ...o,
      method: "POST",
      body: JSON.stringify(e ?? {})
    }), l = await s.text();
    let p;
    if (l)
      try {
        p = JSON.parse(l);
      } catch {
        p = void 0;
      }
    if (!s.ok) {
      const f = p, y = f && typeof f.error == "string" && f.error || `HTTP ${s.status} for ${n}`;
      throw new ea(s.status, n, y, p ?? l);
    }
    return p;
  }
  connectIslandStream(n, e = {}) {
    let o = !1, s = null, l = null, p = null, f = 1e3;
    const y = () => {
      if (s !== null && (clearTimeout(s), s = null), l !== null && (clearTimeout(l), l = null), p) {
        try {
          p.abort();
        } catch {
        }
        p = null;
      }
    }, h = () => {
      if (o) return;
      n.onTransportChange?.("polling");
      const m = async () => {
        if (!o)
          try {
            const w = await this.request("/api/island-state", e);
            o || n.onSnapshot(w);
          } catch (w) {
            o || n.onError?.(w);
          } finally {
            o || (s = setTimeout(() => {
              m();
            }, this.pollIntervalMs));
          }
      };
      m();
    }, k = () => {
      if (o) return;
      const m = f;
      f = Math.min(1e4, Math.round(f * 1.8)), l = setTimeout(() => {
        l = null, o || d();
      }, m);
    }, S = () => {
      const m = new URLSearchParams();
      e.conversationId && m.set("conversationId", e.conversationId), e.sessionId && m.set("sessionId", e.sessionId), e.scope && m.set("scope", e.scope), e.autoFollow !== void 0 && e.autoFollow !== null && m.set("autoFollow", String(e.autoFollow));
      const w = m.toString();
      return w ? `/api/island-stream?${w}` : "/api/island-stream";
    }, d = async () => {
      if (o) return;
      if (this.detectMode() === "sidecar-app") {
        h();
        return;
      }
      const m = typeof AbortController == "function" ? new AbortController() : null;
      p = m;
      try {
        const w = new Headers({ Accept: "text/event-stream" }), B = this.getCsrfToken(), c = this.getSidecarToken();
        B && w.set("X-Agy-Dart-Token", B), c && w.set("X-Sidecar-Token", c);
        const x = await this.getFetchImpl()(S(), {
          method: "GET",
          headers: w,
          signal: m?.signal
        });
        if (x.status === 404 || x.status === 405) {
          h();
          return;
        }
        if (!x.ok || !x.body || typeof x.body.getReader != "function") {
          k();
          return;
        }
        n.onTransportChange?.("sse"), f = 1e3;
        const T = x.body.getReader(), P = new TextDecoder();
        let M = "";
        for (; !o; ) {
          const { done: q, value: I } = await T.read();
          if (q) break;
          if (!I) continue;
          M += P.decode(I, { stream: !0 });
          const z = M.split(/\r?\n/);
          M = z.pop() ?? "";
          for (const N of z) {
            if (!N.startsWith("data:")) continue;
            const G = N.slice(5).trim();
            if (G)
              try {
                const A = JSON.parse(G);
                n.onSnapshot(A);
              } catch (A) {
                n.onError?.(A);
              }
          }
        }
        o || k();
      } catch (w) {
        o || (n.onError?.(w), k());
      } finally {
        p === m && (p = null);
      }
    };
    return d(), {
      stop: () => {
        o = !0, y();
      }
    };
  }
}
var Oe, U, ht, zt, Je = 0, An = [], W = H, Vt = W.__b, jt = W.__r, Qt = W.diffed, Yt = W.__c, Jt = W.unmount, Zt = W.__;
function Mt(t, n) {
  W.__h && W.__h(U, t, Je || n), Je = 0;
  var e = U.__H || (U.__H = { __: [], __h: [] });
  return t >= e.__.length && e.__.push({}), e.__[t];
}
function It(t) {
  return Je = 1, ta(On, t);
}
function ta(t, n, e) {
  var o = Mt(Oe++, 2);
  if (o.t = t, !o.__c && (o.__ = [On(void 0, n), function(f) {
    var y = o.__N ? o.__N[0] : o.__[0], h = o.t(y, f);
    y !== h && (o.__N = [h, o.__[1]], o.__c.setState({}));
  }], o.__c = U, !U.__f)) {
    var s = function(f, y, h) {
      if (!o.__c.__H) return !0;
      var k = !1, S = o.__c.props !== f;
      if (o.__c.__H.__.some(function(m) {
        if (m.__N) {
          k = !0;
          var w = m.__[0];
          m.__ = m.__N, m.__N = void 0, w !== m.__[0] && (S = !0);
        }
      }), l) {
        var d = l.call(this, f, y, h);
        return k ? d || S : d;
      }
      return !k || S;
    };
    U.__f = !0;
    var l = U.shouldComponentUpdate, p = U.componentWillUpdate;
    U.componentWillUpdate = function(f, y, h) {
      if (this.__e) {
        var k = l;
        l = void 0, s(f, y, h), l = k;
      }
      p && p.call(this, f, y, h);
    }, U.shouldComponentUpdate = s;
  }
  return o.__N || o.__;
}
function We(t, n) {
  var e = Mt(Oe++, 3);
  !W.__s && Pn(e.__H, n) && (e.__ = t, e.u = n, U.__H.__h.push(e));
}
function na(t) {
  return Je = 5, aa(function() {
    return { current: t };
  }, []);
}
function aa(t, n) {
  var e = Mt(Oe++, 7);
  return Pn(e.__H, n) && (e.__ = t(), e.__H = n, e.__h = t), e.__;
}
function ia() {
  for (var t; t = An.shift(); ) {
    var n = t.__H;
    if (t.__P && n) try {
      n.__h.some(ze), n.__h.some(Tt), n.__h = [];
    } catch (e) {
      n.__h = [], W.__e(e, t.__v);
    }
  }
}
W.__b = function(t) {
  U = null, Vt && Vt(t);
}, W.__ = function(t, n) {
  t && n.__k && n.__k.__m && (t.__m = n.__k.__m), Zt && Zt(t, n);
}, W.__r = function(t) {
  jt && jt(t), Oe = 0;
  var n = (U = t.__c).__H;
  n && (ht === U ? (n.__h = [], U.__h = [], n.__.some(function(e) {
    e.__N && (e.__ = e.__N), e.u = e.__N = void 0;
  })) : (n.__h.some(ze), n.__h.some(Tt), n.__h = [], Oe = 0)), ht = U;
}, W.diffed = function(t) {
  Qt && Qt(t);
  var n = t.__c;
  n && n.__H && (n.__H.__h.length && (An.push(n) !== 1 && zt === W.requestAnimationFrame || ((zt = W.requestAnimationFrame) || oa)(ia)), n.__H.__.some(function(e) {
    e.u && (e.__H = e.u, e.u = void 0);
  })), ht = U = null;
}, W.__c = function(t, n) {
  n.some(function(e) {
    try {
      e.__h.some(ze), e.__h = e.__h.filter(function(o) {
        return !o.__ || Tt(o);
      });
    } catch (o) {
      n.some(function(s) {
        s.__h && (s.__h = []);
      }), n = [], W.__e(o, e.__v);
    }
  }), Yt && Yt(t, n);
}, W.unmount = function(t) {
  Jt && Jt(t);
  var n, e = t.__c;
  e && e.__H && (e.__H.__.some(function(o) {
    try {
      ze(o);
    } catch (s) {
      n = s;
    }
  }), e.__H = void 0, n && W.__e(n, e.__v));
};
var Xt = typeof requestAnimationFrame == "function";
function oa(t) {
  var n, e = function() {
    clearTimeout(o), Xt && cancelAnimationFrame(n), setTimeout(t);
  }, o = setTimeout(e, 35);
  Xt && (n = requestAnimationFrame(e));
}
function ze(t) {
  var n = U, e = t.__c;
  typeof e == "function" && (t.__c = void 0, e()), U = n;
}
function Tt(t) {
  var n = U;
  t.__c = t.__(), U = n;
}
function Pn(t, n) {
  return !t || t.length !== n.length || n.some(function(e, o) {
    return e !== t[o];
  });
}
function On(t, n) {
  return typeof n == "function" ? n(t) : n;
}
const Hn = "agy-dart-ui-lang", ft = {
  en: {
    pageTitle: "agy-dart Context Inspector",
    appTitle: "agy-dart Context Guard",
    themeModeAuto: "Auto (System)",
    themeModeAutoShort: "Auto",
    themeModeLight: "Light",
    themeModeMocha: "Mocha Dark",
    themeModeMochaShort: "Dark",
    paletteMacaron: "Macaron",
    paletteSakura: "Sakura Snow",
    paletteUnit00: "Unit-00",
    paletteKairos: "Kairos (BL4)",
    palettePandora: "Pandora (BL2)",
    paletteEcho3: "ECHO-3 (BL3)",
    paletteCandy: "Candy Window",
    paletteClassic: "Classic",
    appearanceMenuLabel: "Appearance & theme",
    appearanceMenuTip: "Appearance: {palette} · {mode} (click to choose)",
    appearancePaletteSection: "Palette",
    appearanceThemeSection: "Mode",
    sectionNavTip: "Jump to section",
    navCtxShort: "Ctx",
    navSafetyShort: "Safe",
    navWatchdogShort: "Stall",
    navSavingsShort: "Save",
    navSearchShort: "Find",
    navExemptShort: "Exmt",
    navHealthShort: "Hlth",
    navCtxOverview: "Context Overview",
    navSafetyMonitor: "Safety Monitor",
    navWatchdog: "Stall Guard",
    navSavings: "Context Savings",
    navSearch: "Local Search",
    navExempt: "Exempt File Types",
    navHealth: "Gates & Health",
    scopeConv: "Conversation",
    scopeConvTip: "Active conversation metrics",
    scopeApp: "Session",
    scopeAppTip: "Current app session (since restart)",
    scopeLifetime: "Lifetime",
    scopeLifetimeTip: "All-time cumulative metrics",
    showingStatsFor: "Scope:",
    scopeBannerConv: "CONVERSATION",
    scopeBannerApp: "SESSION",
    scopeBannerLifetime: "LIFETIME (ALL-TIME)",
    disconnected: "Disconnected",
    updating: "Updating...",
    updatedAt: "Updated {t}",
    errorPrefix: "Error: {msg}",
    refreshBtn: "Refresh",
    refreshingBtn: "Refreshing…",
    versionTip: "Current agy-dart Version",
    versionCheckBtn: "Check Update",
    versionCheckTip: "Check for agy-dart updates on GitHub Releases",
    versionCheckingBtn: "Checking...",
    versionUpdateAvailableBtn: "Update v{version}",
    versionChecking: "Checking GitHub Releases for updates...",
    versionUpToDate: "agy-dart is up to date (v{version}).",
    versionAvailable: "New version available: v{current} → v{latest}",
    versionUpdateBtn: "Update Now",
    versionUpdatingBtn: "Updating...",
    versionReleaseBtn: "Release Notes",
    versionDismissBtn: "Dismiss",
    versionCheckFailed: "Could not check for updates.",
    autoUpdateInstallLabel: "Auto-Update",
    autoUpdateInstallTip: "Off by default. When enabled, silently installs same-major GitHub Releases with verified SHA-256 packages.",
    updateSourceAuto: "Auto",
    updateSourceOfficial: "Official",
    updateSourceCn: "CN Mirror",
    updateSourceTip: "Update Source",
    quota5hShort: "5h",
    quotaWkShort: "Wk",
    quotaClickRefreshTip: "Gemini quota — click to refresh",
    quotaTip5hLine: "Gemini 5h quota: {pct}%{reset}",
    quotaTipWkLine: "Gemini weekly quota: {pct}%{reset}",
    quotaTipSynced: "Last synced: {ago} · Click to refresh",
    quotaTipRefreshing: "Refreshing Gemini quota...",
    quotaTipStale: "Last refresh failed · Click to retry",
    quotaResetSoon: "Soon",
    quotaFullShort: "Full",
    quotaJustNow: "just now",
    quotaMinsAgo: "{m}m ago",
    quotaHoursAgo: "{h}h ago",
    autoFollowOnLabel: "Auto-Follow: ON",
    autoFollowOnWithTargetLabel: "Auto-Follow · {target}",
    autoFollowOnTip: "Auto-following latest active window — click to lock onto current conversation",
    autoFollowLockedLabel: "Locked · Auto-Follow",
    autoFollowLockedWithTargetLabel: "Locked · {target}",
    autoFollowLockedTip: "Locked to selected conversation — click to resume auto-following",
    popoutOpenTip: "Open Auto-Follow Companion Window (stays open across all conversations)",
    popoutOpeningTip: "Opening companion window...",
    popoutOpenLabel: "Mini Window",
    popoutOpeningLabel: "Opening...",
    popoutOpenedLabel: "Opened",
    popoutFocusedLabel: "Focused",
    popoutFailedLabel: "Failed",
    popoutNewBadge: "NEW",
    popoutPinOnTip: "Pinned on top — click to unpin companion window",
    popoutPinOffTip: "Pin companion window on top of other windows",
    starHeaderLabel: "Star",
    starHeaderTip: "Star or Watch Releases on GitHub for Antigravity compatibility fixes",
    kvCardTitle: "KV-Cache & Context Watermark",
    kvGlobalKeepaliveLabel: "Global Warm",
    kvGlobalKeepaliveTip: "Global default cache keepalive count (0 = off by default for uncustomized windows; 1–20 = auto-warm count)",
    kvGlobalKeepaliveMaxTip: "Set global default keepalive count (0–20; 0 turns off default keepalive)",
    kvKeepaliveLabel: "Auto-Keepalive",
    kvKeepaliveCustomLabel: "Window Warm",
    kvKeepaliveTip: "Off by default. Sends an OK-only message about 60s before est. expiry and skips when margin is tight.",
    kvKeepaliveMaxTip: "Max auto-keepalive count for this conversation window (1–20)",
    kvKeepaliveIntervalAuto: "Auto",
    kvKeepaliveInterval4m: "Fixed 4min",
    kvKeepaliveInterval9m: "Fixed 9min",
    kvKeepaliveInterval15m: "Fixed 15min",
    kvKeepaliveIntervalCustom: "Custom",
    kvKeepaliveIntervalTip: "Keepalive trigger schedule for this window",
    kvKeepaliveIntervalCustomTip: "Custom fixed keepalive interval in minutes (1–60)",
    kvKeepaliveFollowBtn: "Global",
    kvKeepaliveFollowTip: "Clear custom setting and follow global default",
    kvKeepaliveResetTip: "Reset used keepalive count back to 0",
    kvTtlNotifyLabel: "TTL Alert",
    kvTtlNotifyTip: "Show desktop alerts for expiring high-context caches in windows with warming enabled.",
    kvWarmNowBtn: "Warm 1×",
    kvWarmPendingBtn: "Warming...",
    handoffBrief: "Handoff Brief",
    handoffTipDefault: "Generate cache-friendly compaction / session-switch Handoff Brief",
    handoffRefreshTip: "Regenerate brief from latest workspace & checkpoint state",
    handoffCloseTip: "Close Handoff Brief preview",
    handoffPlaceholder: "Click Handoff Brief to generate snapshot...",
    handoffGenerating: "Generating...",
    handoffGeneratingBody: "Generating cache-friendly handoff brief...",
    handoffEmpty: "(empty handoff brief)",
    handoffTruncated: "truncated",
    handoffError: "Error",
    handoffFailBody: "Failed to build handoff brief: {msg}",
    handoffWarmthCold: "Cache is cold — copy the Fact Brief directly before /compact or opening a new window.",
    handoffWarmthWarm: "Cache is still warm — if switching windows, copy the Handoff Prompt for the current model.",
    handoffWarmthDefault: "Copy the Fact Brief for deterministic state, or the Handoff Prompt to have the current model summarize.",
    handoffGreetingLabel: "Greeting:",
    handoffGreetingTip: "Opening greeting used in the handoff prompt",
    handoffGreetingBaby: "Sweetie (Default)",
    handoffGreetingPartner: "Partner (Neutral)",
    handoffGreetingWingman: "Wingman (Encouraging)",
    handoffGreetingNone: "None (Neutral)",
    handoffGreetingCustom: "Custom...",
    handoffGreetingCustomPlaceholder: "Custom greeting (empty = none)",
    handoffGreetingCustomTip: "Enter a custom greeting (up to 24 chars; leave empty for no greeting)",
    copyBriefBtn: "Copy Fact Brief",
    copyPromptBtn: "Copy Handoff Prompt",
    copyCompactBtn: "Copy /compact Command",
    copiedBtn: "Copied!",
    handoffPromptCopiedBtn: "Prompt Copied!",
    handoffCompactCopiedBtn: "/compact Copied!",
    copyFailedBtn: "Copy failed",
    handoffCopyTip: "Copy deterministic factual Markdown handoff brief to clipboard",
    handoffPromptTip: "Copy semantic handoff instruction with factual anchors",
    handoffCompactTip: "Copy single-line /compact focus command",
    kpiContext: "CURRENT CONTEXT",
    kpiCacheHit: "CACHE HIT",
    kpiGuardSaved: "GUARD SAVED",
    kpiCacheBusts: "CACHE BUSTS",
    kpiRePrefillWaste: "RE-PREFILL WASTE",
    guardSavedSub: "{rate} filtered",
    ctxSynthIdle: "Guard saved ~{tok} tok ({rate}) in this conversation",
    ctxSynthActive: "Window {pct}% used · Guard saved ~{tok} tok ({rate})",
    wmOk: "OK",
    wmHigh: "HIGH >={k}k",
    wmCritical: "CRITICAL >={k}k",
    tempHot: "HOT",
    tempWarm: "WARM",
    tempCold: "COLD",
    ttlBarLabel: "Prompt Cache TTL",
    ttlActiveBar: "Turn active · refreshes on completion",
    ttlActiveBadge: "TTL: turn active",
    ttlWarmBar: "Est. {rem} / {total}",
    ttlExpiredBar: "0s / {total} · Est. expired ({idle} idle)",
    ttlExpiredBadge: "TTL EXPIRED ({idle} idle)",
    ttlExpiringBar: "Est. {rem} / {total} · Expiring soon",
    ttlLeftBadge: "TTL ~{rem} left",
    ttlColdBadge: "TTL: cold",
    guidanceNoCheck: "No check result yet.",
    guidancePass: "The latest check passed — you can keep going.",
    guidancePassNamed: "{name} passed — you can keep going.",
    guidanceFailSingleCheck: "Latest check ({name}) failed. Inspect the latest error first.",
    guidanceTimeout: "Check timed out — outcome is still unknown. You can re-run this check.",
    guidanceCritical: "This conversation is nearly full. Copy the Handoff Brief to capture where you are before compacting.",
    guidanceViewErrorBtn: "View Error",
    guidanceHideErrorBtn: "Hide Error",
    guidanceCopyHandoffBtn: "Copy Handoff Brief",
    errorBadgeLatest: "Latest error",
    errorBadgePrevious: "Previous real failure",
    errorViewerCloseTip: "Close error details",
    errorMetaExit: "exit {code}",
    errorViewerNoExcerpt: "(No raw error output captured; check exited with code {code})",
    errorViewerNoExcerptNoCode: "(No raw error output captured)",
    compTitle: "Context Composition",
    turnsLegend: "green ≥85% · blue ≥50% · red bust",
    turnsLegendSakura: "pink ≥85% · peach ≥50% · berry bust",
    bustAwaiting: "Bust attribution: awaiting transcript...",
    noTranscriptUsage: "No transcript token usage recorded yet.",
    stateOn: "ON",
    stateOff: "OFF",
    safetyCardTitle: "Safety Check",
    safetyCardRegionLabel: "Safety Monitor Audit",
    safetyChecking: "Checking background safety logs...",
    safetyDetailsBtn: "Details",
    safetyHideBtn: "Hide",
    safetyRefreshTip: "Re-scan local Antigravity logs for hidden background checks",
    safetyKpiPrecheck: "5H ROUTINE CHECKS",
    safetyKpiPrecheckTip: "Routine background safety checks in the last 5h (~4,400 triggers 429 heavy fallback)",
    safetyKpiHeavy: "HEAVY REVIEWS",
    safetyKpiHeavyTip: "Full-model background re-reviews (up to ~300K chars each)",
    safetyKpiHidden: "STAGE 1 / LINES",
    safetyKpiHiddenTip: "Stage-1 safety triggers and recognized audit log lines",
    safetyKpi429: "429 & ESCALATIONS",
    safetyKpi429Tip: "HTTP 429 rate-limit hits and fallback escalations",
    safetyHandoffBtn: "Pack Progress & New Chat",
    safetyHandoffTip: "Pack current progress into a short summary so you can continue in a fresh chat",
    safetyCopyReportBtn: "Copy Evidence (Redacted)",
    safetyCopyReportTip: "Copy privacy-scrubbed audit evidence (for bug reports)",
    safetyCopied: "Copied redacted audit evidence",
    safetyCopyFailed: "Copy failed",
    safetyNotifyOff: "Burn Alert: OFF",
    safetyNotifyOn: "Burn Alert: ON",
    safetyNotifyTip: "Opt-in OS desktop alert when background safety actively bursts or hits 429",
    safetyBadgeNotDetected: "No Logs",
    safetyBadgeNoEvents: "No Events",
    safetyBadgeDisabled: "Disabled",
    safetyBadgeOk: "OK",
    safetyBadgeWarn: "Near Limit",
    safetyBadgeBurst: "Bursting",
    safetyBadgeAvalanche: "429 Burst",
    safetyInlineOk: "Normal ({pre}/{lim} routine checks · {heavy} heavy reviews)",
    safetyInlineWarn: "Routine checks at {pre}/{lim} ({pct}%) — approaching rate limit",
    safetyInlineBurst: "Detected {heavy} heavy background reviews — consider starting a fresh chat",
    safetyInlineAvalanche: "Hit {c429} rate-limit/escalation events with {heavy} heavy reviews",
    safetyInlineNotDetected: "No local Antigravity safety logs detected yet",
    safetyInlineNoEvents: "Scanned {bytes} · no background safety events recorded",
    safetyInlineDisabled: "Safety audit disabled in settings",
    safetyRestartNote: "Desktop log rotation/restart truncation detected; cursor state preserved.",
    safetyHeavyCountFmt: "{count}",
    safetyAvgCharsFmt: "avg {avgK}K chars",
    safetyReqsFmt: "{lines} lines parsed",
    safetyPreSubOk: "{pct}% used",
    safetyPreSubWarn: "{pct}% (high)",
    safety429SubFmt: "fallback: {esc}",
    savingsBarTip: "Context Savings: Kept out of context (Green) vs Returned to context (Red)",
    contextSaved: "Context Saved",
    keptOutTip: "Kept out of context",
    returnedTip: "Returned to context",
    pctSaved: "{rate} saved",
    metricReductionTip: "Percentage of large files and command outputs kept out of context",
    metricReductionTitle: "Reduction Rate",
    metricReductionDesc: "Window preserved",
    metricTokensTip: "Calculated tokens saved (~4 bytes per token) by keeping large files and outputs out of context",
    metricTokensTitle: "Tokens Preserved",
    metricTokensDescPrefix: "Reduced by",
    metricFilteredTip: "Total raw data intercepted versus the compact slice actually returned into context",
    metricFilteredTitle: "Data Filtered",
    metricFilteredDesc: "Raw → Returned",
    metricChunksTip: "Searchable content segments indexed locally so the model can retrieve exact details on demand",
    metricChunksTitle: "Search Index Chunks",
    inSourcesOne: "in 1 source",
    inSourcesMany: "in {n} sources",
    wdCardTitle: "Stall Guard",
    wdEnableLabel: "Guard",
    wdNotifyLabel: "Desktop Alert",
    wdEnableTip: "Toggle Sidecar Stall Guard monitoring",
    wdNotifyTip: "Opt-in OS desktop alert when a session appears hung (debounced, OFF by default)",
    wdSilenceLabel: "Silent Time",
    wdSevIdle: "Ready",
    wdSevActive: "Monitoring",
    wdSevSuspect: "Slow Response",
    wdSevStalled: "Likely Hung",
    wdSevSnoozed: "Snoozed",
    wdSevOff: "Paused",
    wdPhaseIdle: "Idle",
    wdPhaseLlm: "AI Thinking",
    wdPhaseTool: "Running Tool",
    wdPhaseBg: "Background / Subagent",
    wdHintIdle: "Idle · Auto-alerts & prepares a rescue handoff if a turn hangs",
    wdHintIdleBg: "Main turn done · Background tasks still running",
    wdHintOff: "Monitoring paused · Click Guard switch above to resume",
    wdBucketLlmLow: "Standard chat",
    wdBucketLlmHigh: "High context",
    wdBucketLlmCompact: "Compacting",
    wdBucketLlmMedia: "High-ctx + images",
    wdBucketLlmReasoning: "Deep reasoning",
    wdBucketLlmUltraHigh: "Ultra-long context",
    wdBucketLlmCompound: "Deep reasoning + long ctx",
    wdBucketSubagentLlm: "Subagent thinking",
    wdBucketToolCmd: "Shell command",
    wdBucketToolMcpLong: "Long MCP task",
    wdBucketToolMcpFast: "MCP tool",
    wdBucketToolRead: "Reading file",
    wdBucketToolHost: "Host tool",
    wdBucketBg: "Background task",
    wdTranscriptGrowing: "Still writing",
    wdSleepGuardTag: "Sleep time adjusted",
    wdSubagentTag: "subagent",
    wdCopyRescueBtn: "Copy Rescue Brief",
    wdViewBriefBtn: "View Brief",
    wdSnoozeBtn: "Snooze 5m",
    wdMarkIdleBtn: "Mark Idle",
    wdOtherAlertPrefix: "Other active alerts:",
    wdSessionsPrefix: "Tracked sessions:",
    wdJumpTip: "Click to jump to conversation ({id})",
    wdCurrentSessionTip: "Current conversation ({id})",
    wdTimerFmt: "{silent} silent / {thresh} hang limit (warn {warn})",
    wdDefaultCauseLabel: "Turn stalled",
    wdDefaultTipCheck: "Inspect the latest active tool or switch to a fresh window with the Rescue Brief.",
    wdDefaultTipCompact: "Copy the Rescue Brief or Snooze 5m if a long operation is expected.",
    rnDetailsTitle: "Remote Push Alerts",
    rnStatusOff: "OFF",
    rnStatusOn: "ON · {ch}",
    rnStatusUnconfigured: "ON (incomplete)",
    rnStatusCircuitOpen: "Paused ({s}s)",
    rnEnableLabel: "Remote Push",
    rnChannelLabel: "Channel",
    rnChannelWebhook: "Webhook",
    rnChannelTelegram: "Telegram",
    rnChannelFeishu: "Feishu / Lark",
    rnChannelDingtalk: "DingTalk",
    rnChannelBark: "Bark",
    rnChannelNtfy: "ntfy",
    rnCooldownLabel: "Cooldown(s)",
    rnUrlLabel: "HTTPS Webhook URL",
    rnUrlServerLabel: "HTTPS Server URL (optional)",
    rnUrlPlaceholder: "https://example.com/webhook",
    rnUrlBarkPlaceholder: "https://api.day.app",
    rnUrlNtfyPlaceholder: "https://ntfy.sh",
    rnTokenSecretLabel: "Signing Secret (optional)",
    rnTokenBotLabel: "Telegram Bot Token",
    rnTokenBarkLabel: "Bark Device Key",
    rnTokenBearerLabel: "Bearer Token (optional)",
    rnTokenPlaceholder: "Enter secret / token...",
    rnTokenSavedHint: "Saved (leave blank to keep)",
    rnClearBtn: "Clear",
    rnTargetChatLabel: "Telegram Chat ID",
    rnTargetTopicLabel: "ntfy Topic",
    rnTargetChatPlaceholder: "-1001234567890",
    rnTargetTopicPlaceholder: "my-agy-alerts",
    rnEventsLabel: "Alert Triggers",
    rnEventStall: "Stall",
    rnEventSafety: "Safety / 429",
    rnEventWatermark: "Context Full",
    rnEventKeepalive: "Keepalive Full",
    rnSaveBtn: "Save",
    rnTestBtn: "Send Test Notification",
    rnTestingBtn: "Sending...",
    rnPrivacyHint: "One-way HTTPS only · Sends sanitized metadata only (project + short title + alert status), never code or secrets.",
    rnEnvLockedBadge: "Env override",
    rnEnvLockedNotice: "Locked by environment variables (AGY_DART_REMOTE_NOTIFY*). Clear env vars to edit here.",
    rnSavedMsg: "Remote push settings saved.",
    rnTestOkMsg: "Test notification sent via {ch} ({ms}ms).",
    rnTestFailMsg: "Test notification failed: {err}",
    rnSaveFailMsg: "Failed to save: {err}",
    searchTitle: "Search Indexed Files & Outputs",
    searchSubtitle: "BM25 + Trigram RRF",
    searchPlaceholder: "Search indexed files, code, logs, errors, symbols...",
    searchBtn: "Search",
    loadingChunks: "Loading chunks for source...",
    searchingFts: "Searching SQLite FTS5...",
    noMatchingChunks: "No matching chunks found.",
    searchFailed: "Search failed: {msg}",
    chunkLabel: "Chunk {i}/{total}",
    recentSourcesTitle: "Recent Indexed Sources & Interceptions",
    purgeConvBtn: "Clear Conversation",
    purgeConvTip: "Clear indexed sources and events for current conversation",
    purgeAppBtn: "Clear Session",
    purgeAppTip: "Clear indexed sources and events recorded since app restart",
    purgeLifetimeBtn: "Reset Lifetime",
    purgeLifetimeTip: "Clear all stored sources, events, and metrics across all sessions",
    loadingSources: "Loading sources...",
    noSourcesView: "No indexed sources or interceptions in current view",
    filteredPrefix: "Filtered ({key}):",
    dedupPrefix: "Dedup {tool}:",
    blockedPrefix: "Blocked {tool}:",
    triggeredBySubagent: "Triggered by subagent: {agent}",
    clickToInspectSource: "Click to view indexed chunks in Search Inspector: {label}",
    chunkOne: "chunk",
    chunkMany: "chunks",
    savedWord: "saved",
    exemptTitle: "Exempt File Types",
    exemptSub: "(Bypass read_file size guard only; keeps read-dedup & cat/curl guards)",
    attachExemptTip: "Files attached directly in chat messages bypass cutoff restrictions so agents can inspect them in full",
    attachExemptText: "@ / Drag-drop attachments always exempt",
    kaMinCtxLabel: "Warm ≥",
    kaMinCtxNoMin: "(no min)",
    kaMinCtxTip: "Minimum context window % for default auto-keepalive (default 15%: 512k≈77k, 256k≈38k, 200k=30k; 0% = no minimum; per-window custom overrides bypass this threshold)",
    cutoffConvLabel: "Cutoff:",
    cutoffAppLabel: "Session Cutoff:",
    cutoffLifetimeLabel: "Global Cutoff:",
    cutoffHostCap: "45 KB (host cap)",
    cutoffCustomFmt: "{size} (custom)",
    cutoffNone: "none",
    resetDefaultsBtn: "Reset Defaults",
    resetDefaultsTip: "Restore default file categories and clear custom extensions",
    fileCategoriesLabel: "File Categories (toggle groups):",
    categoryProtectHint: "Unchecked groups (such as Source Code) are still readable — files over the cutoff guide the AI to inspect outlines and read line slices instead of dumping the whole file.",
    catSummary: "{active} of {total} active",
    catTip: "{name} ({count} types: {sample}) — Click to {action}",
    actionDisable: "disable",
    actionEnable: "enable",
    catImages: "Images",
    catDocuments: "Documents",
    catCode: "Source Code",
    catModels3d: "3D Models",
    catMusic: "Music",
    catVideo: "Video",
    catArchives: "Archives",
    customTypesLabel: "Custom File Types:",
    customCount: "{n} custom",
    noCustomExt: "No custom extensions added.",
    removeCustomTip: "Remove custom exemption",
    customExtPlaceholder: "Add extension (e.g. .csv, .parquet, .log)...",
    invalidExtFmt: "Invalid extension format (e.g. .log or .csv)",
    addBtn: "+ Add",
    exemptScopeExplainPrefix: "Exemptions and cutoffs save to",
    exemptScopeExplainSuffix: "scope (Conversation: this chat; Session: until restart; Lifetime: persistent).",
    gatesHealthTitle: "Lifecycle Gates & Engine Health",
    gatesTitle: "Active Lifecycle Gates",
    cliFilterLabel: "CLI Filter",
    readDedupLabel: "Read Dedup",
    cliFilterTip: "Toggle transparent PreToolUse.overwrite CLI filtering",
    readDedupTip: "Toggle unchanged read_file session deduplication",
    gateReadTip: "Prevents huge files from overflowing the LLM context window and guards against unchanged duplicate re-reads",
    gateReadDisabled: "read_file size cutoff disabled (read-dedup & cat/curl guards stay active)",
    gateReadEnabled: "Soft-guards >{size} un-paged ({noise} logs/minified, {review} diffs); ≤{lines}-line slices + 2-strike dedup",
    gateCmdTip: "Transparently filters noisy dev CLI outputs via PreToolUse.overwrite and blocks unbounded raw file dumps",
    gateCmdLead: "Transparently compacts noisy CLI (",
    gateCmdMid: ", tests, builds) to ≤8.8 KB + blocks unbounded ",
    gateCmdOr: " / ",
    gateLifecycleTip: "Invalidates read-dedup entries on edits and emits zero-prefix-pollution UI-only KV-cache watermark/TTL warnings",
    gateLifecycleDesc: "Prefix-stable snapshot + edit invalidation + UI-only KV-cache watch",
    healthTitle: "Engine & Storage Health",
    vacuumBtn: "Prune & Vacuum",
    vacuumOnlyBtn: "Compact DB",
    vacuumOnlyTip: "Compact SQLite database without deleting records (reclaims unused freelist pages)",
    storageReclaimableFmt: "{size} reclaimable ({pct}%)",
    vacuumingBtn: "Vacuuming...",
    vacuumFreedBtn: "Freed {size}",
    vacuumOkBtn: "Vacuum OK",
    vacuumDeferredBtn: "WAL Pending",
    vacuumTip: "Prune stale records (>14d) and run SQLite VACUUM + WAL checkpoint",
    statusHealthy: "HEALTHY",
    healthStorage: "STORAGE",
    healthStorageTip: "Local native SQLite database engine + disk size",
    healthSearch: "SEARCH MODE",
    healthSearchTip: "Hybrid search combining Porter BM25 + Trigram RRF with heading-aware Markdown chunking",
    healthSearchValue: "BM25 + Tri (MD)",
    healthCap: "INLINE CAP",
    healthCapTip: "Maximum preview slice of command/script output returned into context",
    capFormat: "{size} cap",
    healthCliDedup: "CLI / DEDUP",
    healthCliDedupTip: "Breakdown of CLI filters and unchanged read-dedup saves in current scope",
    starBannerRegionLabel: "GitHub Star Milestone",
    starBannerMsgSavings: "Saved {savedText} of context bloat so far. Antigravity updates fast — Star or Watch releases on GitHub so you never miss compatibility fixes.",
    starBannerMsgAudit: "Your Prompt Cache audit passed. Antigravity updates fast — Star or Watch releases on GitHub so you never miss compatibility fixes.",
    starBannerOpenBtn: "★ Star on GitHub",
    starBannerDismissBtn: "Dismiss",
    starBannerCopyCliBtn: "Copy gh command",
    starBannerCopyCliTip: "Copy gh api -X PUT /user/starred/zou172866/Antigravity-agy-dart to clipboard (never executed automatically)",
    starBannerCopiedNotice: "Copied — run it manually in your terminal.",
    starBannerCopyFailedNotice: "Copy failed — run manually: {cmd}",
    islandCapsuleTip: "Hover or click to expand Dynamic Island; drag to reposition",
    islandDragTip: "Drag to move Dynamic Island",
    islandCollapseTip: "Collapse back to Dynamic Island",
    islandLockOnTip: "Expanded card locked open — click to allow auto-collapse",
    islandLockOffTip: "Lock expanded card open",
    islandHostOnlyOnTip: "Antigravity-only mode ON — click to keep visible across all apps",
    islandHostOnlyOffTip: "Always visible across apps — click to show only inside Antigravity",
    islandQuotaOnTip: "Gemini quota strip ON — click to hide",
    islandQuotaOffTip: "Gemini quota strip OFF — click to show",
    islandAutoLaunchOnTip: "Auto-open on Antigravity launch: ON — click to disable",
    islandAutoLaunchOffTip: "Auto-open on Antigravity launch: OFF — click to enable",
    islandCloseTip: "Close Dynamic Island",
    islandCapsuleBusy: "Busy",
    islandCapsuleReady: "Ready",
    islandCapsuleExpired: "Exp",
    popoutCopyPromptBtn: "Prompt",
    popoutCopyPromptTip: "Generate latest anchors and copy handoff prompt for the active window",
    popoutCopyBriefBtn: "Live Brief",
    popoutCopyBriefTip: "Generate and copy real-time factual Markdown brief",
    popoutCopyCompactBtn: "/compact",
    popoutCopyCompactTip: "Generate latest anchors and copy single-line /compact focus command",
    popoutPreviewShow: "Preview Live Brief",
    popoutPreviewHide: "Hide Preview",
    popoutHandoffBusy: "Generating...",
    popoutHandoffNoTarget: "Waiting for active chat...",
    versionUpdatedTitle: "Updated to v{version}",
    versionUpdateFailed: "Update failed.",
    diagConnecting: "Connecting to agy-dart diagnostics…",
    diagLoading: "Loading agy-dart diagnostics…",
    diagCancelled: "Diagnostic request cancelled.",
    diagTitle: "agy-dart Diagnostics",
    diagStatsTitle: "agy-dart Context Stats",
    diagHealthTitle: "agy-dart Runtime Health",
    diagHealthy: "Healthy",
    diagCheckFailed: "Check Failed"
  },
  zh: {
    pageTitle: "agy-dart 上下文检查器",
    appTitle: "agy-dart 上下文护栏",
    themeModeAuto: "跟随系统",
    themeModeAutoShort: "自动",
    themeModeLight: "浅色",
    themeModeMocha: "摩卡暗色",
    themeModeMochaShort: "暗黑",
    paletteMacaron: "马卡龙",
    paletteSakura: "樱花粉雪",
    paletteUnit00: "零号机",
    paletteKairos: "凯罗斯 BL4",
    palettePandora: "潘多拉 BL2",
    paletteEcho3: "ECHO-3 全息",
    paletteCandy: "糖果弹窗",
    paletteClassic: "经典",
    appearanceMenuLabel: "主题与外观",
    appearanceMenuTip: "外观：{palette} · {mode}（点击展开选择）",
    appearancePaletteSection: "主题配色",
    appearanceThemeSection: "明暗模式",
    sectionNavTip: "快速跳转板块",
    navCtxShort: "总览",
    navSafetyShort: "安检",
    navWatchdogShort: "卡死",
    navSavingsShort: "节省",
    navSearchShort: "检索",
    navExemptShort: "豁免",
    navHealthShort: "健康",
    navCtxOverview: "本次对话上下文总览",
    navSafetyMonitor: "后台安检监测",
    navWatchdog: "防卡死监测",
    navSavings: "上下文节省率",
    navSearch: "本地索引检索",
    navExempt: "豁免文件类型",
    navHealth: "生命周期护栏与存储健康",
    scopeConv: "当前对话",
    scopeConvTip: "当前对话窗口的统计指标",
    scopeApp: "本次会话",
    scopeAppTip: "自 Antigravity 启动以来的统计指标",
    scopeLifetime: "历史累计",
    scopeLifetimeTip: "全历史累计统计指标",
    showingStatsFor: "统计范围：",
    scopeBannerConv: "当前对话",
    scopeBannerApp: "本次会话",
    scopeBannerLifetime: "历史累计（全部）",
    disconnected: "连接已断开",
    updating: "更新中...",
    updatedAt: "更新于 {t}",
    errorPrefix: "错误：{msg}",
    refreshBtn: "刷新",
    refreshingBtn: "刷新中…",
    versionTip: "当前 agy-dart 版本",
    versionCheckBtn: "检查更新",
    versionCheckTip: "从 GitHub Releases 检查 agy-dart 新版本",
    versionCheckingBtn: "检查中...",
    versionUpdateAvailableBtn: "更新 v{version}",
    versionChecking: "正在向 GitHub Releases 检查更新…",
    versionUpToDate: "当前已是最新版本（v{version}）。",
    versionAvailable: "发现新版本：v{current} → v{latest}",
    versionUpdateBtn: "立即更新",
    versionUpdatingBtn: "正在更新...",
    versionReleaseBtn: "查看更新说明",
    versionDismissBtn: "关闭",
    versionCheckFailed: "检查更新失败。",
    autoUpdateInstallLabel: "自动更新",
    autoUpdateInstallTip: "默认关闭。开启后仅对同主版本且带 SHA-256 校验的 GitHub Release 静默升级。",
    updateSourceAuto: "自动",
    updateSourceOfficial: "官方源",
    updateSourceCn: "国内镜像",
    updateSourceTip: "更新源",
    quota5hShort: "5h",
    quotaWkShort: "周",
    quotaClickRefreshTip: "Gemini 剩余额度 — 点击立即刷新",
    quotaTip5hLine: "Gemini 5小时额度：{pct}%{reset}",
    quotaTipWkLine: "Gemini 周额度：{pct}%{reset}",
    quotaTipSynced: "上次同步：{ago} · 点击刷新",
    quotaTipRefreshing: "正在刷新 Gemini 额度...",
    quotaTipStale: "上次刷新失败 · 点击重试",
    quotaResetSoon: "即将重置",
    quotaFullShort: "满额",
    quotaJustNow: "刚刚",
    quotaMinsAgo: "{m} 分钟前",
    quotaHoursAgo: "{h} 小时前",
    autoFollowOnLabel: "自动跟随：开",
    autoFollowOnWithTargetLabel: "自动跟随 · {target}",
    autoFollowOnTip: "自动跟随最新活跃窗口 — 点击锁定当前对话",
    autoFollowLockedLabel: "已锁定 · 点此恢复跟随",
    autoFollowLockedWithTargetLabel: "已锁定 · {target}",
    autoFollowLockedTip: "当前锁定在手动选择的对话 — 点击恢复自动跟随",
    popoutOpenTip: "一键弹出「自动跟随独立小窗」（切任意新旧对话都常驻显示）",
    popoutOpeningTip: "正在打开独立小窗...",
    popoutOpenLabel: "悬浮小窗",
    popoutOpeningLabel: "打开中...",
    popoutOpenedLabel: "已打开",
    popoutFocusedLabel: "已置前",
    popoutFailedLabel: "打开失败",
    popoutNewBadge: "NEW",
    popoutPinOnTip: "已始终置顶 — 点击取消独立小窗置顶",
    popoutPinOffTip: "点击让独立小窗始终置顶浮在最前",
    starHeaderLabel: "Star",
    starHeaderTip: "去 GitHub 点 Star / Watch Releases 跟进 Antigravity 兼容修复",
    kvCardTitle: "本次对话上下文总览",
    kvGlobalKeepaliveLabel: "全局加热",
    kvGlobalKeepaliveTip: "全局默认缓存续温次数（0 = 默认关闭；1–20 = 默认自动加热次数）",
    kvGlobalKeepaliveMaxTip: "设置全局默认续温次数（0–20 次；填 0 关闭默认自动加热）",
    kvKeepaliveLabel: "自动续温",
    kvKeepaliveCustomLabel: "本窗续温",
    kvKeepaliveTip: "默认关闭。在预计到期前约 60 秒发送仅回复 OK 的消息，余量过窄时自动跳过。",
    kvKeepaliveMaxTip: "当前对话允许自动续温的最大次数（1–20 次）",
    kvKeepaliveIntervalAuto: "动态(现方案)",
    kvKeepaliveInterval4m: "固定 4min",
    kvKeepaliveInterval9m: "固定 9min",
    kvKeepaliveInterval15m: "固定 15min",
    kvKeepaliveIntervalCustom: "自定义",
    kvKeepaliveIntervalTip: "本窗口续温触发策略",
    kvKeepaliveIntervalCustomTip: "自定义固定续温间隔（1–60 分钟）",
    kvKeepaliveFollowBtn: "随全局",
    kvKeepaliveFollowTip: "清除本窗口独立覆盖，恢复跟随全局设置",
    kvKeepaliveResetTip: "手动将当前对话已续温次数重置为 0",
    kvTtlNotifyLabel: "临期提醒",
    kvTtlNotifyTip: "为开启续温的窗口显示高上下文缓存临期桌面提醒。",
    kvWarmNowBtn: "续温 1×",
    kvWarmPendingBtn: "续温中...",
    handoffBrief: "交接简报",
    handoffTipDefault: "生成缓存友好的上下文压缩 / 跨窗口交接简报",
    handoffRefreshTip: "基于最新工作区与检查点重新生成简报",
    handoffCloseTip: "收起交接简报预览",
    handoffPlaceholder: "点击右上角「交接简报」生成当前会话快照...",
    handoffGenerating: "生成中...",
    handoffGeneratingBody: "正在生成交接简报...",
    handoffEmpty: "（空交接简报）",
    handoffTruncated: "已截断",
    handoffError: "出错",
    handoffFailBody: "生成交接简报失败：{msg}",
    handoffWarmthCold: "缓存已冷 — 优先直接复制「事实简报」用于 /compact 或新窗口接手。",
    handoffWarmthWarm: "缓存尚热 — 准备换窗时可复制「给当前窗口的交接指令」让当前模型总结。",
    handoffWarmthDefault: "可直接复制「事实简报」，或在换窗前复制「交接指令」给当前模型整理。",
    handoffGreetingLabel: "指令称呼：",
    handoffGreetingTip: "交接指令开头与生成交接单首句使用的称呼风格",
    handoffGreetingBaby: "宝宝（默认）",
    handoffGreetingPartner: "伙伴（中性鼓励）",
    handoffGreetingWingman: "战友（并肩鼓励）",
    handoffGreetingNone: "无称呼（纯通用）",
    handoffGreetingCustom: "自定义...",
    handoffGreetingCustomPlaceholder: "输入称呼（留空=无称呼）",
    handoffGreetingCustomTip: "输入自定义称呼（最多 24 字；留空则按无称呼处理）",
    copyBriefBtn: "复制事实简报",
    copyPromptBtn: "复制给当前窗口的交接指令",
    copyCompactBtn: "复制 /compact 压缩指令",
    copiedBtn: "已复制",
    handoffPromptCopiedBtn: "指令已复制",
    handoffCompactCopiedBtn: "压缩指令已复制",
    copyFailedBtn: "复制失败",
    handoffCopyTip: "复制由本地事实确定的 Markdown 交接简报到剪贴板",
    handoffPromptTip: "复制含本次快照事实锚点的语义交接指令",
    handoffCompactTip: "复制单行 /compact 焦点指令",
    kpiContext: "当前上下文",
    kpiCacheHit: "缓存命中率",
    kpiGuardSaved: "已挡冗余",
    kpiCacheBusts: "缓存失效",
    kpiRePrefillWaste: "重填浪费",
    guardSavedSub: "已省 {rate}",
    ctxSynthIdle: "本次对话护栏已挡住 ~{tok} tok 冗余（节省 {rate}）",
    ctxSynthActive: "窗口已用 {pct}% · 护栏已挡住 ~{tok} tok 冗余（节省 {rate}）",
    wmOk: "正常",
    wmHigh: "偏高 >={k}k",
    wmCritical: "告急 >={k}k",
    tempHot: "热缓存",
    tempWarm: "温缓存",
    tempCold: "冷缓存",
    ttlBarLabel: "提示词缓存 TTL",
    ttlActiveBar: "执行中 · 本轮完成后刷新",
    ttlActiveBadge: "TTL：执行中",
    ttlWarmBar: "预计 {rem} / {total}",
    ttlExpiredBar: "0s / {total} · 预计已过期（空闲 {idle}）",
    ttlExpiredBadge: "TTL 已过期（空闲 {idle}）",
    ttlExpiringBar: "预计 {rem} / {total} · 即将过期",
    ttlLeftBadge: "TTL 约剩 {rem}",
    ttlColdBadge: "TTL：冷态",
    guidanceNoCheck: "还没有检查结果。",
    guidancePass: "刚才的检查通过了，可以接着做。",
    guidancePassNamed: "{name} 通过了，可以接着做。",
    guidanceFailSingleCheck: "最近一次检查（{name}）没过。先看最近一次报错。",
    guidanceTimeout: "检查超时，结果还不知道。可以重跑这项检查。",
    guidanceCritical: "这段对话快满了。先复制交接简报，记下做到哪儿，再压缩。",
    guidanceViewErrorBtn: "看报错",
    guidanceHideErrorBtn: "收起报错",
    guidanceCopyHandoffBtn: "复制交接简报",
    errorBadgeLatest: "最近一次报错",
    errorBadgePrevious: "上一次真实报错",
    errorViewerCloseTip: "收起报错详情",
    errorMetaExit: "退出码 {code}",
    errorViewerNoExcerpt: "（未捕获到原始报错输出；检查退出码 {code}）",
    errorViewerNoExcerptNoCode: "（未捕获到原始报错输出）",
    compTitle: "上下文构成",
    turnsLegend: "绿 ≥85% · 蓝 ≥50% · 红 失效",
    turnsLegendSakura: "粉 ≥85% · 桃 ≥50% · 莓 失效",
    bustAwaiting: "失效归因：等待会话轨迹...",
    noTranscriptUsage: "暂未记录到会话 Token 用量。",
    stateOn: "开",
    stateOff: "关",
    safetyCardTitle: "后台安检监测",
    safetyCardRegionLabel: "后台安检监测",
    safetyChecking: "正在查看后台安检日志...",
    safetyDetailsBtn: "详情",
    safetyHideBtn: "收起",
    safetyRefreshTip: "立即重新扫描本机 Antigravity 后台安检日志",
    safetyKpiPrecheck: "近 5h 常规安检",
    safetyKpiPrecheckTip: "近 5 小时后台轻量预检次数；超过约 4,400 次容易撞限流触发大模型重审",
    safetyKpiHeavy: "大模型白审",
    safetyKpiHeavyTip: "后台升级拉大模型重审长聊天记录的次数与平均字符数",
    safetyKpiHidden: "一级触发 / 已解析行",
    safetyKpiHiddenTip: "一级安检触发数与已识别日志行数",
    safetyKpi429: "429 与升级次数",
    safetyKpi429Tip: "HTTP 429 限流命中与降级重审次数",
    safetyHandoffBtn: "整理进度，换新对话",
    safetyHandoffTip: "把当前对话做到哪了自动整理成一小段文字，换新对话继续干",
    safetyCopyReportBtn: "复制排查证据（已去隐私）",
    safetyCopyReportTip: "仅在需要反馈问题时一键复制脱敏证据",
    safetyCopied: "已复制脱敏审计证据",
    safetyCopyFailed: "复制失败",
    safetyNotifyOff: "偷烧弹窗提醒：关",
    safetyNotifyOn: "偷烧弹窗提醒：开",
    safetyNotifyTip: "开启后，一旦后台安检狂烧额度或撞上 429，立刻弹桌面通知提醒换新窗",
    safetyBadgeNotDetected: "无日志",
    safetyBadgeNoEvents: "无记录",
    safetyBadgeDisabled: "已关闭",
    safetyBadgeOk: "正常",
    safetyBadgeWarn: "快到上限",
    safetyBadgeBurst: "正在偷烧额度",
    safetyBadgeAvalanche: "429 疯狂偷烧",
    safetyInlineOk: "运行正常（常规安检 {pre}/{lim} 次 · 大模型重审 {heavy} 次）",
    safetyInlineWarn: "常规安检已达 {pre}/{lim}（{pct}%），快到限流红线，建议放缓并发",
    safetyInlineBurst: "检测到 {heavy} 次后台大模型重审，建议换新对话止血",
    safetyInlineAvalanche: "已触发 {c429} 次 429 限流/升级，伴随 {heavy} 次大模型重审",
    safetyInlineNotDetected: "暂未检测到本机反重力安检日志（不影响正常使用）",
    safetyInlineNoEvents: "已扫描 {bytes} · 暂无后台安检事件记录",
    safetyInlineDisabled: "已在设置中关闭监测",
    safetyRestartNote: "提示：检测到桌面端日志截断/重启，agy-dart 游标状态已保留。",
    safetyHeavyCountFmt: "{count} 次",
    safetyAvgCharsFmt: "均 {avgK}K 字符",
    safetyReqsFmt: "已解析 {lines} 行",
    safetyPreSubOk: "已用 {pct}%（安全）",
    safetyPreSubWarn: "已用 {pct}%（偏高）",
    safety429SubFmt: "升级：{esc} 次",
    savingsBarTip: "上下文节省比例：已挡在上下文外（绿） vs 实际注入上下文（红）",
    contextSaved: "上下文节省率",
    keptOutTip: "已挡在上下文外",
    returnedTip: "实际注入上下文",
    pctSaved: "已省 {rate}",
    metricReductionTip: "大文件与命令输出被挡在上下文之外的体积比例",
    metricReductionTitle: "压缩节省率",
    metricReductionDesc: "上下文留存比例",
    metricTokensTip: "按约 4 字节 / Token 估算通过拦截与过滤节省的 Token 数",
    metricTokensTitle: "已省 Token",
    metricTokensDescPrefix: "已减少注入",
    metricFilteredTip: "原始拦截数据总量对比实际注入模型的精简内容",
    metricFilteredTitle: "已过滤数据",
    metricFilteredDesc: "原始拦截 → 实际注入",
    metricChunksTip: "已写入本地 SQLite FTS5 索引的分块数，支持按需精准检索",
    metricChunksTitle: "本地索引分块",
    inSourcesOne: "共 1 个来源",
    inSourcesMany: "共 {n} 个来源",
    wdCardTitle: "防卡死监测",
    wdEnableLabel: "防卡死",
    wdNotifyLabel: "桌面弹窗",
    wdEnableTip: "开关防卡死监测：开启后 AI 长时间卡住无输出会自动预警并准备交接简报",
    wdNotifyTip: "默认关闭：勾选后，判定疑似卡死时弹出系统桌面通知",
    wdSilenceLabel: "已无新输出",
    wdSevIdle: "正常待命",
    wdSevActive: "正常监测中",
    wdSevSuspect: "响应偏慢",
    wdSevStalled: "疑似卡死",
    wdSevSnoozed: "已延后提醒",
    wdSevOff: "已关闭",
    wdPhaseIdle: "空闲",
    wdPhaseLlm: "AI 思考/输出中",
    wdPhaseTool: "执行工具中",
    wdPhaseBg: "后台任务/子代理",
    wdHintIdle: "对话空闲中 · AI 长时间无输出时会自动预警并备好交接简报",
    wdHintIdleBg: "主对话已结束 · 后台任务仍在运行",
    wdHintOff: "已暂停卡死监测 · 点击右上角开关可重新开启",
    wdBucketLlmLow: "常规对话",
    wdBucketLlmHigh: "高上下文",
    wdBucketLlmCompact: "压缩上下文中",
    wdBucketLlmMedia: "高上下文含图片",
    wdBucketLlmReasoning: "深度推理",
    wdBucketLlmUltraHigh: "超长上下文",
    wdBucketLlmCompound: "深度推理·超长窗",
    wdBucketSubagentLlm: "子代理推理",
    wdBucketToolCmd: "终端命令",
    wdBucketToolMcpLong: "长耗时 MCP",
    wdBucketToolMcpFast: "MCP 工具",
    wdBucketToolRead: "读取文件",
    wdBucketToolHost: "编辑器工具",
    wdBucketBg: "后台任务",
    wdTranscriptGrowing: "正在持续输出",
    wdSleepGuardTag: "已扣减休眠时间",
    wdSubagentTag: "子代理",
    wdCopyRescueBtn: "复制抢救简报",
    wdViewBriefBtn: "展开简报",
    wdSnoozeBtn: "延后 5 分钟",
    wdMarkIdleBtn: "标为空闲",
    wdOtherAlertPrefix: "其他会话告警：",
    wdSessionsPrefix: "多窗口会话：",
    wdJumpTip: "点击跳转到该会话（{id}）",
    wdCurrentSessionTip: "当前会话（{id}）",
    wdTimerFmt: "已等 {silent} / 超 {thresh} 判定卡死（{warn} 提醒）",
    wdDefaultCauseLabel: "对话疑似卡死",
    wdDefaultTipCheck: "检查当前工具状态，或复制抢救简报在新窗口继续。",
    wdDefaultTipCompact: "若为正常长耗时任务，可点击延后 5 分钟或复制抢救简报。",
    rnDetailsTitle: "远程推送告警",
    rnStatusOff: "关",
    rnStatusOn: "开 · {ch}",
    rnStatusUnconfigured: "开（未配完整）",
    rnStatusCircuitOpen: "熔断冷却 ({s}s)",
    rnEnableLabel: "远程推送",
    rnChannelLabel: "通道",
    rnChannelWebhook: "Webhook",
    rnChannelTelegram: "Telegram",
    rnChannelFeishu: "飞书 / Lark",
    rnChannelDingtalk: "钉钉",
    rnChannelBark: "Bark",
    rnChannelNtfy: "ntfy",
    rnCooldownLabel: "冷却(秒)",
    rnUrlLabel: "HTTPS Webhook 地址",
    rnUrlServerLabel: "HTTPS 服务地址（可选）",
    rnUrlPlaceholder: "https://example.com/webhook",
    rnUrlBarkPlaceholder: "https://api.day.app",
    rnUrlNtfyPlaceholder: "https://ntfy.sh",
    rnTokenSecretLabel: "加签密钥（可选）",
    rnTokenBotLabel: "Telegram Bot Token",
    rnTokenBarkLabel: "Bark Device Key",
    rnTokenBearerLabel: "Bearer Token（可选）",
    rnTokenPlaceholder: "输入密钥或 Token...",
    rnTokenSavedHint: "已保存（留空保持不变）",
    rnClearBtn: "清除",
    rnTargetChatLabel: "Telegram Chat ID",
    rnTargetTopicLabel: "ntfy Topic",
    rnTargetChatPlaceholder: "-1001234567890",
    rnTargetTopicPlaceholder: "my-agy-alerts",
    rnEventsLabel: "触发告警项",
    rnEventStall: "卡死超时",
    rnEventSafety: "后台偷烧/429",
    rnEventWatermark: "上下文临满",
    rnEventKeepalive: "续温耗尽",
    rnSaveBtn: "保存配置",
    rnTestBtn: "发送测试通知",
    rnTestingBtn: "发送中...",
    rnPrivacyHint: "仅单向 HTTPS 推送 · 只发脱敏元数据（项目名 + 短标题 + 告警状态），绝不发送代码或密钥。",
    rnEnvLockedBadge: "环境变量覆盖",
    rnEnvLockedNotice: "当前受环境变量（AGY_DART_REMOTE_NOTIFY*）锁定；清除环境变量后可在此编辑。",
    rnSavedMsg: "远程推送配置已保存。",
    rnTestOkMsg: "测试通知已通过 {ch} 发送成功（{ms}ms）。",
    rnTestFailMsg: "测试通知发送失败：{err}",
    rnSaveFailMsg: "保存失败：{err}",
    searchTitle: "本地索引检索",
    searchSubtitle: "BM25 + Trigram RRF",
    searchPlaceholder: "搜索已索引的文件、代码、日志、报错或符号...",
    searchBtn: "搜索",
    loadingChunks: "正在加载该来源的分块...",
    searchingFts: "正在检索 SQLite FTS5...",
    noMatchingChunks: "未找到匹配分块。",
    searchFailed: "搜索失败：{msg}",
    chunkLabel: "分块 {i}/{total}",
    recentSourcesTitle: "最近索引来源与拦截记录",
    purgeConvBtn: "清空当前对话",
    purgeConvTip: "清空当前对话的索引来源与统计事件",
    purgeAppBtn: "清空本次会话",
    purgeAppTip: "清空本次应用启动后记录的索引与事件",
    purgeLifetimeBtn: "重置全部历史",
    purgeLifetimeTip: "清空所有会话存储的全部索引来源、事件与统计",
    loadingSources: "正在加载来源...",
    noSourcesView: "当前范围暂无索引来源或拦截记录",
    filteredPrefix: "已过滤 ({key})：",
    dedupPrefix: "去重拦截 {tool}：",
    blockedPrefix: "已拦截 {tool}：",
    triggeredBySubagent: "由子 Agent 触发：{agent}",
    clickToInspectSource: "点击在索引检索中查看分块：{label}",
    chunkOne: "分块",
    chunkMany: "分块",
    savedWord: "已省",
    exemptTitle: "豁免文件类型",
    exemptSub: "（仅跳过 read_file 体积拦截，保留读去重与 cat/curl 防护）",
    attachExemptTip: "聊天中通过 @ 或拖拽直接附加的文件始终豁免截断，保证模型完整查看",
    attachExemptText: "@ / 拖拽附件始终豁免",
    kaMinCtxLabel: "续温门槛",
    kaMinCtxNoMin: "（无门槛）",
    kaMinCtxTip: "默认自动续温的上下文窗口百分比门槛（默认 15%：512k≈77k、256k≈38k、200k=30k；填 0% 无门槛；单窗口手动开启/自定义续温不受此门槛限制）",
    cutoffConvLabel: "截断阈值：",
    cutoffAppLabel: "会话阈值：",
    cutoffLifetimeLabel: "全局阈值：",
    cutoffHostCap: "45 KB（宿主上限）",
    cutoffCustomFmt: "{size}（自定义）",
    cutoffNone: "不限制",
    resetDefaultsBtn: "恢复默认",
    resetDefaultsTip: "恢复默认文件分组并清空自定义扩展名",
    fileCategoriesLabel: "文件分组（点击开关）：",
    categoryProtectHint: "未勾选分组（如源代码）并非禁止读取，而是在文件超过截断阈值时引导 AI 先看大纲再按行分段精读，防止大文件撑爆上下文。",
    catSummary: "已启用 {active} / {total} 组",
    catTip: "{name}（{count} 种：{sample}）— 点击{action}",
    actionDisable: "关闭",
    actionEnable: "启用",
    catImages: "图片",
    catDocuments: "文档",
    catCode: "源代码",
    catModels3d: "3D 模型",
    catMusic: "音频",
    catVideo: "视频",
    catArchives: "压缩包",
    customTypesLabel: "自定义扩展名：",
    customCount: "{n} 项自定义",
    noCustomExt: "暂无自定义扩展名。",
    removeCustomTip: "移除该自定义豁免",
    customExtPlaceholder: "添加扩展名（如 .csv, .parquet, .log）...",
    invalidExtFmt: "扩展名格式无效（例如 .log 或 .csv）",
    addBtn: "+ 添加",
    exemptScopeExplainPrefix: "当前写入",
    exemptScopeExplainSuffix: "范围（当前对话仅本窗口；本次会话重启前有效；历史累计持久化）。",
    gatesHealthTitle: "生命周期护栏与存储健康",
    gatesTitle: "生命周期护栏状态",
    cliFilterLabel: "CLI 过滤",
    readDedupLabel: "读去重",
    cliFilterTip: "开关透明 CLI 输出降噪（PreToolUse.overwrite）",
    readDedupTip: "开关同会话未变更文件二次读取去重",
    gateReadTip: "防止超大文件撑爆上下文，并拦截未修改文件的重复读取",
    gateReadDisabled: "read_file 体积拦截已关闭（读去重与 cat/curl 防护仍生效）",
    gateReadEnabled: ">{size} 未分页软护栏（日志/压缩 {noise}，diff/patch {review}）；≤{lines} 行切片 + 二次读去重",
    gateCmdTip: "通过 PreToolUse.overwrite 透明压缩开发命令输出，并硬拒绝无界整文件打印",
    gateCmdLead: "透明压缩高频 CLI（",
    gateCmdMid: "、测试、构建）至 ≤8.8 KB，并拦截无界 ",
    gateCmdOr: " / ",
    gateLifecycleTip: "编辑文件自动失效读去重缓存，并通过零前缀污染 UI-only 通道推送 KV-Cache 水位/TTL 预警",
    gateLifecycleDesc: "前缀稳定启动快照 + 编辑自动失效去重 + 零污染 UI-only 缓存监控",
    healthTitle: "引擎与存储健康",
    vacuumBtn: "清理并压缩库",
    vacuumOnlyBtn: "无损压缩库",
    vacuumOnlyTip: "仅执行 SQLite VACUUM 回收空洞页（不删除任何已索引记录）",
    storageReclaimableFmt: "可回收 {size}（{pct}%）",
    vacuumingBtn: "压缩中...",
    vacuumFreedBtn: "已释放 {size}",
    vacuumOkBtn: "压缩完成",
    vacuumDeferredBtn: "待截断 WAL",
    vacuumTip: "清理超过 14 天的过期记录并执行 SQLite VACUUM 与 WAL 检查点",
    statusHealthy: "健康",
    healthStorage: "存储引擎",
    healthStorageTip: "本地原生 SQLite 数据库引擎与磁盘占用",
    healthSearch: "检索模式",
    healthSearchTip: "Porter BM25 + Trigram RRF 混合检索，支持 Markdown 标题感知分块",
    healthSearchValue: "BM25 + Tri (MD)",
    healthCap: "内联上限",
    healthCapTip: "单次工具/沙盒输出内联返回给模型的最大体积上限",
    capFormat: "上限 {size}",
    healthCliDedup: "过滤 / 去重",
    healthCliDedupTip: "当前范围内 CLI 过滤与未变读去重的生效次数",
    starBannerRegionLabel: "GitHub Star 里程碑",
    starBannerMsgSavings: "已为你累计拦下 {savedText} 冗余上下文。Antigravity 更新频繁，去 GitHub 点个 Star / Watch 防下次失效找不到修复版。",
    starBannerMsgAudit: "Prompt Cache 体检已通过。Antigravity 更新频繁，去 GitHub 点个 Star / Watch 防下次失效找不到修复版。",
    starBannerOpenBtn: "★ 去 GitHub 点 Star",
    starBannerDismissBtn: "不再提示",
    starBannerCopyCliBtn: "复制 gh 命令",
    starBannerCopyCliTip: "仅将 gh api -X PUT /user/starred/zou172866/Antigravity-agy-dart 复制到剪贴板，绝不自动执行",
    starBannerCopiedNotice: "已复制，需自行在终端运行",
    starBannerCopyFailedNotice: "复制失败，可手动执行：{cmd}",
    islandCapsuleTip: "悬停或点击展开灵动岛卡片；按住可拖动位置",
    islandDragTip: "按住拖动调整灵动岛位置",
    islandCollapseTip: "收起回灵动岛胶囊",
    islandLockOnTip: "已锁定展开 — 点击恢复移开鼠标自动收起",
    islandLockOffTip: "锁定展开卡片（移开鼠标不自动收起）",
    islandHostOnlyOnTip: "仅在 Antigravity 内显示：开 — 点击切回全局常驻悬浮",
    islandHostOnlyOffTip: "全局常驻悬浮中 — 点击切为仅在 Antigravity 内显示",
    islandQuotaOnTip: "Gemini 额度条：开 — 点击隐藏",
    islandQuotaOffTip: "Gemini 额度条：关 — 点击显示",
    islandAutoLaunchOnTip: "启动 Antigravity 时自动打开灵动岛：开 — 点击关闭",
    islandAutoLaunchOffTip: "启动 Antigravity 时自动打开灵动岛：关 — 点击开启",
    islandCloseTip: "关闭灵动岛",
    islandCapsuleBusy: "忙碌",
    islandCapsuleReady: "就绪",
    islandCapsuleExpired: "过期",
    popoutCopyPromptBtn: "交接提示",
    popoutCopyPromptTip: "自动拉取当前对话最新锚点并复制给当前窗口的交接简报口令",
    popoutCopyBriefBtn: "实时简报",
    popoutCopyBriefTip: "自动生成并复制当前对话的最新实时 Markdown 事实简报",
    popoutCopyCompactBtn: "/compact",
    popoutCopyCompactTip: "自动拉取最新锚点并复制单行 /compact 焦点压缩指令",
    popoutPreviewShow: "预览实时简报",
    popoutPreviewHide: "收起预览",
    popoutHandoffBusy: "生成中...",
    popoutHandoffNoTarget: "等待识别当前对话...",
    versionUpdatedTitle: "已更新至 v{version}",
    versionUpdateFailed: "更新失败。",
    diagConnecting: "正在连接 agy-dart 诊断…",
    diagLoading: "正在加载 agy-dart 诊断…",
    diagCancelled: "诊断请求已取消。",
    diagTitle: "agy-dart 诊断",
    diagStatsTitle: "agy-dart 上下文统计",
    diagHealthTitle: "agy-dart 运行时健康",
    diagHealthy: "健康",
    diagCheckFailed: "检查异常"
  }
};
function en(t) {
  const n = String(t ?? "").trim().toLowerCase();
  return n === "zh" || n === "en" ? n : null;
}
function ra(t = {}) {
  try {
    const n = t.search ?? (typeof window < "u" ? window.location?.search ?? "" : ""), e = new URLSearchParams(n), o = en(e.get("lang"));
    if (o) return o;
  } catch {
  }
  try {
    const n = t.storage !== void 0 ? t.storage : typeof localStorage < "u" ? localStorage : null;
    if (n) {
      const e = en(n.getItem(Hn));
      if (e) return e;
    }
  } catch {
  }
  try {
    if ((t.navigatorLanguage ?? (typeof navigator < "u" ? navigator.language ?? "" : "")).trim().toLowerCase().startsWith("zh"))
      return "zh";
  } catch {
  }
  return "en";
}
function sa(t, n = typeof localStorage < "u" ? localStorage : null) {
  try {
    n?.setItem(Hn, t);
  } catch {
  }
}
function la(t, n) {
  if (!n) return t;
  let e = t;
  for (const [o, s] of Object.entries(n))
    e = e.split(`{${o}}`).join(String(s ?? ""));
  return e;
}
function i(t, n, e) {
  const s = (ft[t] ?? ft.en)[n] ?? ft.en[n] ?? n;
  return la(s, e);
}
function Q(t) {
  const n = Number(t || 0);
  return !Number.isFinite(n) || n <= 0 ? "0 B" : n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${(n / 1024).toFixed(1)} KB` : `${(n / (1024 * 1024)).toFixed(2)} MB`;
}
function te(t) {
  const n = Math.max(0, Math.round(Number(t || 0)));
  if (n < 60) return `${n}s`;
  const e = Math.floor(n / 60), o = n % 60;
  return o === 0 ? `${e}m` : `${e}m${o}s`;
}
function me(t) {
  const n = Math.max(0, Math.round(Number(t || 0)));
  return n >= 1e3 ? `${Math.round(n / 1e3)}k` : String(n);
}
function ca(t = typeof document < "u" ? document : null) {
  const n = t?.querySelector('meta[name="agy-dart-version"]')?.getAttribute("content")?.trim() ?? "";
  return !n || n === "__AGY_DART_VERSION__" ? "--" : n.startsWith("v") ? n : `v${n}`;
}
function da(t, n, e = Date.now()) {
  if (!t || t <= 0) return i(n, "quotaJustNow");
  const o = Math.max(0, Math.floor((e - t) / 1e3));
  if (o < 60) return i(n, "quotaJustNow");
  const s = Math.floor(o / 60);
  return s < 60 ? i(n, "quotaMinsAgo", { m: s }) : i(n, "quotaHoursAgo", { h: Math.floor(s / 60) });
}
function Ze(t, n, e, o = Date.now()) {
  if (!t || t <= 0)
    return n >= 100 ? i(e, "quotaFullShort") : "--";
  const s = t - o;
  if (s <= 0) return i(e, "quotaResetSoon");
  const l = Math.ceil(s / 6e4);
  if (l < 60) return `${l}m`;
  const p = Math.floor(l / 60), f = l % 60;
  if (p < 24) return f > 0 ? `${p}h${f}m` : `${p}h`;
  const y = Math.floor(p / 24), h = p % 24;
  return h > 0 ? `${y}d${h}h` : `${y}d`;
}
async function ua(t, n = typeof document < "u" ? document : null) {
  if (!t) return !1;
  if (typeof navigator < "u" && navigator.clipboard && typeof navigator.clipboard.writeText == "function")
    try {
      return await navigator.clipboard.writeText(t), !0;
    } catch {
    }
  if (n && n.body && typeof n.createElement == "function") {
    const e = n.createElement("textarea");
    e.value = t, e.setAttribute("readonly", ""), e.style.position = "fixed", e.style.top = "-9999px", e.style.left = "-9999px", n.body.appendChild(e), e.focus(), e.select();
    try {
      return !!n.execCommand("copy");
    } catch {
      return !1;
    } finally {
      n.body.removeChild(e);
    }
  }
  return !1;
}
const tn = [
  {
    id: "images",
    labelKey: "catImages",
    extensions: [".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".ico", ".tiff", ".psd"]
  },
  {
    id: "documents",
    labelKey: "catDocuments",
    extensions: [".pdf", ".docx", ".doc", ".xlsx", ".xls", ".pptx", ".ppt", ".odt", ".rtf"]
  },
  {
    id: "code",
    labelKey: "catCode",
    extensions: [".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".py", ".rs", ".go", ".java", ".c", ".cpp", ".h", ".cs", ".html", ".css", ".yaml", ".yml", ".sh", ".ps1"]
  },
  {
    id: "models3d",
    labelKey: "catModels3d",
    extensions: [".blend", ".fbx", ".obj", ".gltf", ".glb", ".stl", ".dae", ".3ds", ".step", ".iges"]
  },
  {
    id: "music",
    labelKey: "catMusic",
    extensions: [".mp3", ".wav", ".ogg", ".flac", ".aac", ".m4a", ".wma", ".midi"]
  },
  {
    id: "video",
    labelKey: "catVideo",
    extensions: [".mp4", ".mov", ".avi", ".mkv", ".webm", ".flv", ".wmv", ".m4v"]
  },
  {
    id: "archives",
    labelKey: "catArchives",
    extensions: [".zip", ".tar", ".gz", ".7z", ".rar", ".wasm"]
  }
], pa = /* @__PURE__ */ new Set([2048, 4096, 8192, 16384, 32768, 46080, 65536, 0]);
function ha({ state: t, store: n }) {
  const { locale: e } = t, [o, s] = It(""), l = t.island?.windowTokens ?? t.cacheDiag?.modelProfile?.windowTokens ?? 2e5, p = Math.max(1, Math.round(l / 1e3)), f = Math.round(l * t.warmMinCtxPct / 100 / 1e3), y = t.warmMinCtxPct <= 0 ? i(e, "kaMinCtxNoMin") : `≈${f}k/${p}k`, h = t.scope === "lifetime" ? i(e, "cutoffLifetimeLabel") : t.scope === "app" ? i(e, "cutoffAppLabel") : i(e, "cutoffConvLabel"), k = t.scope === "app" ? i(e, "scopeApp") : t.scope === "lifetime" ? i(e, "scopeLifetime") : i(e, "scopeConv"), S = !pa.has(t.cutoffBytes), d = async () => {
    await n.addCustomExemption(o) && s("");
  };
  return /* @__PURE__ */ a(
    "details",
    {
      id: "exempt-accordion",
      "data-band": "exempt",
      class: "card accordion-band",
      open: !0,
      "data-popout-hide": "true",
      children: [
        /* @__PURE__ */ a("summary", { class: "accordion-summary", children: [
          /* @__PURE__ */ a("span", { class: "accordion-left", children: [
            /* @__PURE__ */ a("svg", { class: "accordion-chevron", fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", "stroke-linejoin": "round", d: "M9 5l7 7-7 7" }) }),
            /* @__PURE__ */ a("h2", { class: "card-title", children: i(e, "exemptTitle") }),
            /* @__PURE__ */ a("span", { class: "muted-note", children: i(e, "exemptSub") })
          ] }),
          /* @__PURE__ */ a("span", { class: "accordion-right", children: [
            /* @__PURE__ */ a("span", { id: "category-summary", class: "mono muted-note", children: i(e, "catSummary", {
              active: t.activeCategories.length,
              total: tn.length
            }) }),
            /* @__PURE__ */ a("span", { id: "custom-count", class: "mono muted-note", children: i(e, "customCount", { n: t.customExtensions.length }) })
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "accordion-body", children: [
          /* @__PURE__ */ a("div", { class: "card-head", children: [
            /* @__PURE__ */ a("span", { class: "muted-note", title: i(e, "attachExemptTip"), children: i(e, "attachExemptText") }),
            /* @__PURE__ */ a("div", { class: "card-actions", children: [
              /* @__PURE__ */ a("div", { id: "ka-min-ctx-control", class: "cutoff-control", title: i(e, "kaMinCtxTip"), children: [
                /* @__PURE__ */ a("span", { id: "ka-min-ctx-label", children: i(e, "kaMinCtxLabel") }),
                /* @__PURE__ */ a(
                  "input",
                  {
                    id: "ka-min-ctx-pct-input",
                    type: "number",
                    min: 0,
                    max: 100,
                    step: 1,
                    class: "cutoff-num-input",
                    value: String(t.warmMinCtxPct),
                    onWheel: (m) => {
                      document.activeElement === m.currentTarget && m.currentTarget.blur();
                    },
                    onChange: (m) => n.setWarmMinCtxPct(Number(m.target.value || 0))
                  }
                ),
                /* @__PURE__ */ a("span", { class: "mono muted-note", children: "%" }),
                /* @__PURE__ */ a("span", { id: "ka-min-ctx-k-hint", class: "mono muted-note", children: y })
              ] }),
              /* @__PURE__ */ a("div", { class: "cutoff-control", children: [
                /* @__PURE__ */ a("span", { id: "cutoff-scope-label", children: h }),
                /* @__PURE__ */ a(
                  "select",
                  {
                    id: "cutoff-select",
                    class: "cutoff-select",
                    value: String(t.cutoffBytes),
                    onChange: (m) => void n.setCutoffBytes(Number(m.target.value || 0)),
                    children: [
                      /* @__PURE__ */ a("option", { value: "2048", children: "2 KB" }),
                      /* @__PURE__ */ a("option", { value: "4096", children: "4 KB" }),
                      /* @__PURE__ */ a("option", { value: "8192", children: "8 KB" }),
                      /* @__PURE__ */ a("option", { value: "16384", children: "16 KB" }),
                      /* @__PURE__ */ a("option", { value: "32768", children: "32 KB" }),
                      /* @__PURE__ */ a("option", { id: "cutoff-host-opt", value: "46080", children: i(e, "cutoffHostCap") }),
                      /* @__PURE__ */ a("option", { value: "65536", children: "64 KB" }),
                      /* @__PURE__ */ a("option", { id: "cutoff-none-opt", value: "0", children: i(e, "cutoffNone") }),
                      S && /* @__PURE__ */ a("option", { "data-custom-cutoff": "1", value: String(t.cutoffBytes), children: i(e, "cutoffCustomFmt", { size: Q(t.cutoffBytes) }) })
                    ]
                  }
                )
              ] }),
              /* @__PURE__ */ a(
                "button",
                {
                  id: "reset-exempt-btn",
                  type: "button",
                  class: "btn btn-ghost btn-sm",
                  title: i(e, "resetDefaultsTip"),
                  onClick: () => void n.resetExemptions(),
                  children: i(e, "resetDefaultsBtn")
                }
              )
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "rn-field-label", children: i(e, "fileCategoriesLabel") }),
          /* @__PURE__ */ a("div", { class: "footnote", children: i(e, "categoryProtectHint") }),
          /* @__PURE__ */ a("div", { id: "category-toggles", class: "chip-group", children: tn.map((m) => {
            const w = t.activeCategories.includes(m.id), B = i(e, m.labelKey), c = m.extensions.slice(0, 6).join(", ") + (m.extensions.length > 6 ? ", ..." : ""), x = i(e, "catTip", {
              name: B,
              count: m.extensions.length,
              sample: c,
              action: i(e, w ? "actionDisable" : "actionEnable")
            });
            return /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                "data-cat": m.id,
                class: `toggle-chip ${w ? "is-on" : ""}`,
                "aria-pressed": w,
                title: x,
                onClick: () => void n.toggleExemptCategory(m.id),
                children: [
                  /* @__PURE__ */ a("span", { class: "toggle-chip-dot", "aria-hidden": "true" }),
                  /* @__PURE__ */ a("span", { children: B })
                ]
              },
              m.id
            );
          }) }),
          /* @__PURE__ */ a("div", { class: "rn-field-block", children: [
            /* @__PURE__ */ a("div", { class: "rn-field-label", children: i(e, "customTypesLabel") }),
            /* @__PURE__ */ a("div", { id: "exempt-tags", class: "chip-group", children: t.customExtensions.length === 0 ? /* @__PURE__ */ a("span", { class: "muted-note", children: i(e, "noCustomExt") }) : t.customExtensions.map((m) => /* @__PURE__ */ a("span", { class: "ext-chip", children: [
              /* @__PURE__ */ a("span", { children: m }),
              /* @__PURE__ */ a(
                "button",
                {
                  type: "button",
                  "data-ext": m,
                  class: "ext-remove",
                  title: i(e, "removeCustomTip"),
                  onClick: () => void n.removeCustomExemption(m),
                  children: "×"
                }
              )
            ] }, m)) }),
            /* @__PURE__ */ a("div", { class: "input-row", children: [
              /* @__PURE__ */ a(
                "input",
                {
                  id: "new-exempt-input",
                  type: "text",
                  class: "text-input",
                  placeholder: i(e, "customExtPlaceholder"),
                  value: o,
                  onInput: (m) => s(m.target.value),
                  onKeyDown: (m) => {
                    m.key === "Enter" && !m.isComposing && d();
                  }
                }
              ),
              /* @__PURE__ */ a(
                "button",
                {
                  id: "add-exempt-btn",
                  type: "button",
                  class: "btn",
                  onClick: () => void d(),
                  children: i(e, "addBtn")
                }
              )
            ] }),
            t.exemptError && /* @__PURE__ */ a("div", { class: "muted-note val-danger", children: t.exemptError })
          ] }),
          /* @__PURE__ */ a("div", { id: "exempt-scope-explain", class: "footnote", children: [
            i(e, "exemptScopeExplainPrefix"),
            " ",
            /* @__PURE__ */ a("strong", { id: "exempt-scope-note", children: k }),
            " ",
            i(e, "exemptScopeExplainSuffix")
          ] })
        ] })
      ]
    }
  );
}
function fa({ state: t, store: n }) {
  if (!t.isFramelessIsland)
    return null;
  const { locale: e } = t, o = t.island, s = !!o?.hasUsage, l = s ? Math.max(0, Math.min(100, Math.round(o?.contextPct ?? 0))) : 0, p = (o?.watermark ?? "ok").toLowerCase(), f = p === "critical" || l >= 85 ? "critical" : p === "warn" || p === "high" || l >= 65 ? "warn" : "ok", y = !!o?.isBusy, h = o?.ttlRemainingSec ?? -1, k = y ? i(e, "islandCapsuleBusy") : h === 0 ? i(e, "islandCapsuleExpired") : h > 0 ? te(h) : i(e, "islandCapsuleReady"), S = o?.activeConversationTitle?.trim() || "agy-dart";
  return /* @__PURE__ */ a(ke, { children: [
    /* @__PURE__ */ a(
      "div",
      {
        id: "island-capsule-bar",
        class: "island-capsule-bar",
        role: "button",
        tabIndex: 0,
        title: i(e, "islandCapsuleTip"),
        "aria-label": "Dynamic Island capsule",
        onClick: () => n.handleFramelessCapsuleClick(),
        onMouseDown: (d) => {
          d.button === 0 && d.target?.id === "island-capsule-dot" && n.handleFramelessDragMouseDown(d.detail);
        },
        onKeyDown: (d) => {
          (d.key === "Enter" || d.key === " ") && (d.preventDefault(), n.expandFramelessIsland({ lock: !0 }));
        },
        children: [
          /* @__PURE__ */ a(
            "span",
            {
              id: "island-capsule-dot",
              class: `island-capsule-dot ${y ? "is-busy" : ""}`,
              "data-level": f,
              "aria-hidden": "true"
            }
          ),
          /* @__PURE__ */ a("span", { id: "island-capsule-pct", class: "island-capsule-pct mono", children: s ? `${l}%` : "--%" }),
          /* @__PURE__ */ a("span", { class: "island-capsule-track", "aria-hidden": "true", children: /* @__PURE__ */ a(
            "span",
            {
              id: "island-capsule-fill",
              class: "island-capsule-fill",
              "data-level": f,
              style: { width: `${l.toFixed(1)}%` }
            }
          ) }),
          /* @__PURE__ */ a("span", { id: "island-capsule-ttl", class: "island-capsule-ttl mono", children: k })
        ]
      }
    ),
    /* @__PURE__ */ a("div", { id: "island-frameless-strip", class: "island-frameless-strip", children: [
      /* @__PURE__ */ a(
        "div",
        {
          id: "island-frameless-drag",
          class: "island-frameless-drag",
          title: i(e, "islandDragTip"),
          onMouseDown: (d) => {
            d.button === 0 && n.handleFramelessDragMouseDown(d.detail);
          },
          onDblClick: () => n.toggleFramelessLock(),
          children: [
            /* @__PURE__ */ a(
              "span",
              {
                id: "island-strip-dot",
                class: `island-capsule-dot ${y ? "is-busy" : ""}`,
                "data-level": f,
                "aria-hidden": "true"
              }
            ),
            /* @__PURE__ */ a("span", { id: "island-frameless-title", class: "island-frameless-title", title: S, children: S })
          ]
        }
      ),
      /* @__PURE__ */ a("div", { class: "island-frameless-actions", children: [
        /* @__PURE__ */ a(
          "button",
          {
            id: "island-collapse-btn",
            type: "button",
            class: "island-micro-btn",
            title: i(e, "islandCollapseTip"),
            "aria-label": i(e, "islandCollapseTip"),
            onClick: () => n.collapseFramelessIsland({ force: !0, suppressHoverUntilExit: !0 }),
            children: /* @__PURE__ */ a("svg", { fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2.2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", "stroke-linejoin": "round", d: "M18 15l-6-6-6 6" }) })
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "island-lock-btn",
            type: "button",
            class: "island-micro-btn",
            "data-active": t.islandLocked ? "1" : "0",
            "aria-pressed": t.islandLocked,
            title: i(e, t.islandLocked ? "islandLockOnTip" : "islandLockOffTip"),
            "aria-label": i(e, t.islandLocked ? "islandLockOnTip" : "islandLockOffTip"),
            onClick: () => n.toggleFramelessLock(),
            children: /* @__PURE__ */ a("svg", { fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: [
              /* @__PURE__ */ a("rect", { x: "5", y: "11", width: "14", height: "9", rx: "2" }),
              /* @__PURE__ */ a("path", { "stroke-linecap": "round", d: "M8 11V7a4 4 0 118 0v4" })
            ] })
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "island-pin-btn",
            type: "button",
            class: "island-micro-btn",
            "data-active": t.popoutPinned ? "1" : "0",
            "aria-pressed": t.popoutPinned,
            title: i(e, t.popoutPinned ? "popoutPinOnTip" : "popoutPinOffTip"),
            "aria-label": i(e, t.popoutPinned ? "popoutPinOnTip" : "popoutPinOffTip"),
            onClick: () => void n.togglePopoutPin(),
            children: /* @__PURE__ */ a("svg", { fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", "stroke-linejoin": "round", d: "M12 17v5m-5-5h10l-1.5-4.5V6a1 1 0 00-1-1h-5a1 1 0 00-1 1v6.5L7 17z" }) })
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "island-hostonly-btn",
            type: "button",
            class: "island-micro-btn",
            "data-active": t.islandHostOnly ? "1" : "0",
            "aria-pressed": t.islandHostOnly,
            title: i(e, t.islandHostOnly ? "islandHostOnlyOnTip" : "islandHostOnlyOffTip"),
            "aria-label": i(e, t.islandHostOnly ? "islandHostOnlyOnTip" : "islandHostOnlyOffTip"),
            onClick: () => void n.toggleFramelessHostOnly(),
            children: /* @__PURE__ */ a("svg", { fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: [
              /* @__PURE__ */ a("rect", { x: "3", y: "4", width: "18", height: "14", rx: "2" }),
              /* @__PURE__ */ a("path", { "stroke-linecap": "round", d: "M8 20h8" })
            ] })
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "island-quota-btn",
            type: "button",
            class: "island-micro-btn",
            "data-active": t.popoutShowQuota ? "1" : "0",
            "aria-pressed": t.popoutShowQuota,
            title: i(e, t.popoutShowQuota ? "islandQuotaOnTip" : "islandQuotaOffTip"),
            "aria-label": i(e, t.popoutShowQuota ? "islandQuotaOnTip" : "islandQuotaOffTip"),
            onClick: () => void n.toggleFramelessShowQuota(),
            children: /* @__PURE__ */ a("svg", { fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", "stroke-linejoin": "round", d: "M4 18V10m6 8V6m6 12v-5m4 5v-8" }) })
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "island-autolaunch-btn",
            type: "button",
            class: "island-micro-btn",
            "data-active": t.islandAutoLaunch ? "1" : "0",
            "aria-pressed": t.islandAutoLaunch,
            title: i(e, t.islandAutoLaunch ? "islandAutoLaunchOnTip" : "islandAutoLaunchOffTip"),
            "aria-label": i(e, t.islandAutoLaunch ? "islandAutoLaunchOnTip" : "islandAutoLaunchOffTip"),
            onClick: () => void n.toggleFramelessAutoLaunch(),
            children: /* @__PURE__ */ a("svg", { fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", "stroke-linejoin": "round", d: "M13 3L4 14h7l-1 7 9-11h-7l1-7z" }) })
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "island-close-btn",
            type: "button",
            class: "island-micro-btn is-close",
            title: i(e, "islandCloseTip"),
            "aria-label": i(e, "islandCloseTip"),
            onClick: () => n.closeFramelessIsland(),
            children: /* @__PURE__ */ a("svg", { fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2.2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", d: "M6 6l12 12M18 6L6 18" }) })
          }
        )
      ] })
    ] })
  ] });
}
function ma(t) {
  return t <= 0 ? 0 : Math.min(800, Math.max(50, Math.round(t / 40)));
}
function ga({ state: t, store: n }) {
  const { locale: e } = t, o = !!t.doctor?.ok && t.doctor?.doctor?.integrity === "ok", s = e === "zh" ? "：" : ": ", l = t.doctor?.doctor?.health, p = (l?.dbSizeBytes ?? 0) + (l?.walSizeBytes ?? 0), f = Number(l?.reclaimableBytes ?? 0), y = Number(l?.reclaimablePct ?? 0), h = f > 0 && (f >= 65536 || y >= 10), k = t.stats?.stats?.breakdown, S = k?.cliFilters ?? 0, d = k?.dedups ?? 0, m = t.cutoffBytes === 0 ? i(e, "gateReadDisabled") : i(e, "gateReadEnabled", {
    size: Q(t.cutoffBytes),
    lines: ma(t.cutoffBytes),
    noise: "16 KB",
    review: "128 KB"
  }), w = t.maintenanceStatus === "running" ? i(e, "vacuumingBtn") : t.maintenanceStatus === "deferred" ? i(e, "vacuumDeferredBtn") : t.maintenanceStatus === "ok" ? t.maintenanceReclaimedBytes > 0 ? i(e, "vacuumFreedBtn", { size: Q(t.maintenanceReclaimedBytes) }) : i(e, "vacuumOkBtn") : i(e, "vacuumBtn");
  return /* @__PURE__ */ a(
    "details",
    {
      id: "gates-health-accordion",
      "data-band": "health",
      class: "card accordion-band",
      open: !0,
      "data-popout-hide": "true",
      children: [
        /* @__PURE__ */ a("summary", { class: "accordion-summary", children: [
          /* @__PURE__ */ a("span", { class: "accordion-left", children: [
            /* @__PURE__ */ a("svg", { class: "accordion-chevron", fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", "stroke-linejoin": "round", d: "M9 5l7 7-7 7" }) }),
            /* @__PURE__ */ a("h2", { class: "card-title", children: i(e, "gatesHealthTitle") })
          ] }),
          /* @__PURE__ */ a("span", { class: "accordion-right", children: /* @__PURE__ */ a(
            "span",
            {
              id: "doctor-status",
              class: `badge ${o ? "is-ok" : t.doctor ? "is-danger" : ""}`,
              children: t.doctor ? i(e, o ? "statusHealthy" : "diagCheckFailed") : "--"
            }
          ) })
        ] }),
        /* @__PURE__ */ a("div", { class: "accordion-body", children: [
          /* @__PURE__ */ a("div", { class: "card-head", children: [
            /* @__PURE__ */ a("span", { class: "card-title", children: i(e, "gatesTitle") }),
            /* @__PURE__ */ a("div", { class: "card-actions", children: [
              /* @__PURE__ */ a(
                "button",
                {
                  id: "toggle-cli-filter-btn",
                  type: "button",
                  class: `toggle-chip ${t.cliFilterEnabled ? "is-on" : ""}`,
                  "data-enabled": t.cliFilterEnabled ? "1" : "0",
                  "aria-pressed": t.cliFilterEnabled,
                  title: i(e, "cliFilterTip"),
                  onClick: () => void n.toggleCliFilter(),
                  children: [
                    i(e, "cliFilterLabel"),
                    s,
                    i(e, t.cliFilterEnabled ? "stateOn" : "stateOff")
                  ]
                }
              ),
              /* @__PURE__ */ a(
                "button",
                {
                  id: "toggle-read-dedup-btn",
                  type: "button",
                  class: `toggle-chip ${t.readDedupEnabled ? "is-on" : ""}`,
                  "data-enabled": t.readDedupEnabled ? "1" : "0",
                  "aria-pressed": t.readDedupEnabled,
                  title: i(e, "readDedupTip"),
                  onClick: () => void n.toggleReadDedup(),
                  children: [
                    i(e, "readDedupLabel"),
                    s,
                    i(e, t.readDedupEnabled ? "stateOn" : "stateOff")
                  ]
                }
              )
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "gate-list", children: [
            /* @__PURE__ */ a("div", { class: "gate-item", title: i(e, "gateReadTip"), children: [
              /* @__PURE__ */ a("span", { class: "gate-bullet", "aria-hidden": "true" }),
              /* @__PURE__ */ a("div", { children: [
                /* @__PURE__ */ a("span", { class: "gate-name", children: "PreToolUse (read_file):" }),
                /* @__PURE__ */ a("span", { id: "gate-read-cutoff", children: m })
              ] })
            ] }),
            /* @__PURE__ */ a("div", { class: "gate-item", title: i(e, "gateCmdTip"), children: [
              /* @__PURE__ */ a("span", { class: "gate-bullet", "aria-hidden": "true" }),
              /* @__PURE__ */ a("div", { children: [
                /* @__PURE__ */ a("span", { class: "gate-name", children: "PreToolUse (run_command):" }),
                /* @__PURE__ */ a("span", { children: [
                  i(e, "gateCmdLead"),
                  /* @__PURE__ */ a("code", { children: "git" }),
                  i(e, "gateCmdMid"),
                  /* @__PURE__ */ a("code", { children: "cat" }),
                  i(e, "gateCmdOr"),
                  /* @__PURE__ */ a("code", { children: "Get-Content" })
                ] })
              ] })
            ] }),
            /* @__PURE__ */ a("div", { class: "gate-item", title: i(e, "gateLifecycleTip"), children: [
              /* @__PURE__ */ a("span", { class: "gate-bullet", "aria-hidden": "true" }),
              /* @__PURE__ */ a("div", { children: [
                /* @__PURE__ */ a("span", { class: "gate-name", children: "SessionStart / PostToolUse / PreInvocation:" }),
                /* @__PURE__ */ a("span", { children: i(e, "gateLifecycleDesc") })
              ] })
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "health-divider", children: [
            /* @__PURE__ */ a("div", { class: "card-head", children: [
              /* @__PURE__ */ a("span", { class: "card-title", children: i(e, "healthTitle") }),
              /* @__PURE__ */ a("div", { class: "card-actions", children: [
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "vacuum-only-btn",
                    type: "button",
                    class: `btn btn-ghost btn-sm ${h ? "" : "hidden"}`,
                    title: i(e, "vacuumOnlyTip"),
                    disabled: t.maintenanceStatus === "running",
                    onClick: () => void n.runMaintenance("optimize"),
                    children: i(e, "vacuumOnlyBtn")
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "vacuum-btn",
                    type: "button",
                    class: "btn btn-ghost btn-sm",
                    title: i(e, "vacuumTip"),
                    disabled: t.maintenanceStatus === "running",
                    onClick: () => void n.runMaintenance("vacuum"),
                    children: w
                  }
                )
              ] })
            ] }),
            /* @__PURE__ */ a("div", { class: "metrics-grid", children: [
              /* @__PURE__ */ a("div", { class: "metric-tile", title: i(e, "healthStorageTip"), children: [
                /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(e, "healthStorage") }),
                /* @__PURE__ */ a("span", { id: "db-size-label", class: "metric-tile-val tabular", children: p > 0 ? Q(p) : "SQLite (WAL)" }),
                h && /* @__PURE__ */ a("span", { id: "db-reclaimable-sub", class: "metric-tile-desc tabular", children: i(e, "storageReclaimableFmt", {
                  size: Q(f),
                  pct: Math.round(y)
                }) })
              ] }),
              /* @__PURE__ */ a("div", { class: "metric-tile", title: i(e, "healthSearchTip"), children: [
                /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(e, "healthSearch") }),
                /* @__PURE__ */ a("span", { class: "metric-tile-val", children: i(e, "healthSearchValue") })
              ] }),
              /* @__PURE__ */ a("div", { class: "metric-tile", title: i(e, "healthCapTip"), children: [
                /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(e, "healthCap") }),
                /* @__PURE__ */ a("span", { id: "sandbox-cap", class: "metric-tile-val tabular", children: i(e, "capFormat", { size: "7.9 KB" }) })
              ] }),
              /* @__PURE__ */ a("div", { class: "metric-tile", title: i(e, "healthCliDedupTip"), children: [
                /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(e, "healthCliDedup") }),
                /* @__PURE__ */ a("span", { id: "cli-dedup-counts", class: "metric-tile-val tabular", children: [
                  S,
                  " / ",
                  d
                ] })
              ] })
            ] })
          ] })
        ] })
      ]
    }
  );
}
function va() {
  return /* @__PURE__ */ a("svg", { width: "13", height: "13", viewBox: "0 0 16 16", fill: "none", "aria-hidden": "true", children: /* @__PURE__ */ a(
    "path",
    {
      d: "M8 1.5l1.6 4.4L14 7.5l-4.4 1.6L8 13.5l-1.6-4.4L2 7.5l4.4-1.6L8 1.5z",
      stroke: "currentColor",
      "stroke-width": "1.35",
      "stroke-linejoin": "round"
    }
  ) });
}
function Ft() {
  return /* @__PURE__ */ a("svg", { width: "13", height: "13", viewBox: "0 0 16 16", fill: "none", "aria-hidden": "true", children: /* @__PURE__ */ a(
    "path",
    {
      d: "M13.2 8a5.2 5.2 0 1 1-1.4-3.55M13.5 2.5v2.6h-2.6",
      stroke: "currentColor",
      "stroke-width": "1.4",
      "stroke-linecap": "round",
      "stroke-linejoin": "round"
    }
  ) });
}
function ya() {
  return /* @__PURE__ */ a("svg", { width: "12", height: "12", viewBox: "0 0 16 16", fill: "none", "aria-hidden": "true", children: /* @__PURE__ */ a(
    "path",
    {
      d: "M8 1.7l1.95 3.95 4.35.63-3.15 3.07.74 4.34L8 11.64l-3.89 2.05.74-4.34L1.7 6.28l4.35-.63L8 1.7z",
      stroke: "currentColor",
      "stroke-width": "1.3",
      "stroke-linejoin": "round"
    }
  ) });
}
function ka() {
  return /* @__PURE__ */ a("svg", { width: "12", height: "12", viewBox: "0 0 16 16", fill: "none", "aria-hidden": "true", children: [
    /* @__PURE__ */ a("rect", { x: "2", y: "3", width: "12", height: "10", rx: "2", stroke: "currentColor", "stroke-width": "1.3" }),
    /* @__PURE__ */ a("path", { d: "M2 6h12", stroke: "currentColor", "stroke-width": "1.3" })
  ] });
}
function nn() {
  return /* @__PURE__ */ a("svg", { width: "12", height: "12", viewBox: "0 0 16 16", fill: "none", "aria-hidden": "true", children: /* @__PURE__ */ a(
    "path",
    {
      d: "M4 4l8 8M12 4l-8 8",
      stroke: "currentColor",
      "stroke-width": "1.5",
      "stroke-linecap": "round"
    }
  ) });
}
function an({ palette: t, className: n = "appearance-palette-icon" }) {
  switch (t) {
    case "macaron":
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("rect", { x: "3", y: "3", width: "8", height: "8", rx: "2", fill: "#FFC900", stroke: "#141414", "stroke-width": "1.8" }),
        /* @__PURE__ */ a("rect", { x: "13", y: "3", width: "8", height: "8", rx: "2", fill: "#FF90E8", stroke: "#141414", "stroke-width": "1.8" }),
        /* @__PURE__ */ a("rect", { x: "3", y: "13", width: "8", height: "8", rx: "2", fill: "#98F5FF", stroke: "#141414", "stroke-width": "1.8" }),
        /* @__PURE__ */ a("rect", { x: "13", y: "13", width: "8", height: "8", rx: "2", fill: "#B1FF6B", stroke: "#141414", "stroke-width": "1.8" })
      ] });
    case "sakura":
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("circle", { cx: "12", cy: "12", r: "9", fill: "#FFE5EC", stroke: "#FF8FAB", "stroke-width": "1.8" }),
        /* @__PURE__ */ a("circle", { cx: "9.2", cy: "9.6", r: "2.2", fill: "#FF8FAB" }),
        /* @__PURE__ */ a("circle", { cx: "14.9", cy: "9.9", r: "1.9", fill: "#FFC2D1" }),
        /* @__PURE__ */ a("circle", { cx: "12.2", cy: "15.0", r: "2.0", fill: "#733146" })
      ] });
    case "unit00":
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("rect", { x: "3", y: "3", width: "18", height: "18", rx: "3", fill: "#E9F5FD", stroke: "#246EA8", "stroke-width": "1.8" }),
        /* @__PURE__ */ a("path", { d: "M3 7.5h18", stroke: "#68A5D4", "stroke-width": "1.2" }),
        /* @__PURE__ */ a("rect", { x: "6.5", y: "10.2", width: "4.4", height: "7.2", rx: "1.6", stroke: "#173A54", "stroke-width": "1.7" }),
        /* @__PURE__ */ a("rect", { x: "13.1", y: "10.2", width: "4.4", height: "7.2", rx: "1.6", stroke: "#246EA8", "stroke-width": "1.7" }),
        /* @__PURE__ */ a("circle", { cx: "17.5", cy: "5.3", r: "1.1", fill: "#C43B59" })
      ] });
    case "kairos":
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("circle", { cx: "12", cy: "12", r: "9", fill: "#191F2B", stroke: "#07090D", "stroke-width": "2" }),
        /* @__PURE__ */ a("path", { d: "M7.6 16.8L12 6.4L16.4 16.8", stroke: "#FFB900", "stroke-width": "2.2", "stroke-linecap": "round", "stroke-linejoin": "round" }),
        /* @__PURE__ */ a("circle", { cx: "12", cy: "14.2", r: "1.6", fill: "#00D2FF" })
      ] });
    case "pandora":
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("circle", { cx: "12", cy: "12", r: "9", fill: "#FFCC00", stroke: "#141414", "stroke-width": "2" }),
        /* @__PURE__ */ a("path", { d: "M7.6 16.8L12 6.4L16.4 16.8", stroke: "#141414", "stroke-width": "2.2", "stroke-linecap": "round", "stroke-linejoin": "round" }),
        /* @__PURE__ */ a("circle", { cx: "12", cy: "14.2", r: "1.6", fill: "#11CCCF", stroke: "#141414", "stroke-width": "1" })
      ] });
    case "echo3":
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("circle", { cx: "12", cy: "12", r: "9", fill: "#0E0B26", stroke: "#11CCCF", "stroke-width": "2" }),
        /* @__PURE__ */ a("path", { d: "M7.6 16.8L12 6.4L16.4 16.8", stroke: "#11CCCF", "stroke-width": "2.2", "stroke-linecap": "round", "stroke-linejoin": "round" }),
        /* @__PURE__ */ a("circle", { cx: "12", cy: "14.2", r: "1.6", fill: "#FCB100" })
      ] });
    case "candy":
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("rect", { x: "3", y: "3", width: "18", height: "18", rx: "3.5", fill: "#F4F4F0", stroke: "#141414", "stroke-width": "1.8" }),
        /* @__PURE__ */ a("path", { d: "M3 6.5A3.5 3.5 0 0 1 6.5 3h11A3.5 3.5 0 0 1 21 6.5V9H3V6.5z", fill: "#98F5FF", stroke: "#141414", "stroke-width": "1.8" }),
        /* @__PURE__ */ a("circle", { cx: "7.2", cy: "6.2", r: "1.3", fill: "#FF90E8", stroke: "#141414", "stroke-width": "0.9" }),
        /* @__PURE__ */ a("rect", { x: "6", y: "11.6", width: "5.4", height: "6.2", rx: "1.3", fill: "#B1FF6B", stroke: "#141414", "stroke-width": "1.4" }),
        /* @__PURE__ */ a("rect", { x: "13", y: "11.6", width: "5", height: "6.2", rx: "1.3", fill: "#FFC900", stroke: "#141414", "stroke-width": "1.4" })
      ] });
    case "classic":
    default:
      return /* @__PURE__ */ a("svg", { class: n, width: "14", height: "14", viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: [
        /* @__PURE__ */ a("rect", { x: "3.5", y: "3.5", width: "7", height: "7", rx: "1.8" }),
        /* @__PURE__ */ a("rect", { x: "13.5", y: "3.5", width: "7", height: "7", rx: "1.8" }),
        /* @__PURE__ */ a("rect", { x: "3.5", y: "13.5", width: "7", height: "7", rx: "1.8" }),
        /* @__PURE__ */ a("rect", { x: "13.5", y: "13.5", width: "7", height: "7", rx: "1.8" })
      ] });
  }
}
const on = [
  { key: "thinking", label: "Thinking" },
  { key: "file_reads", label: "Files" },
  { key: "tool_results", label: "Tools" },
  { key: "assistant", label: "Assistant" },
  { key: "user", label: "User" },
  { key: "tool_calls", label: "Calls" },
  { key: "media", label: "Media" }
];
function ba({ state: t, store: n }) {
  const { locale: e } = t, o = t.cacheDiag, s = o, l = t.island, p = t.stats?.stats, f = l?.contextTokens ?? 0, y = l?.windowTokens ?? o?.modelProfile?.windowTokens ?? 2e5, h = typeof l?.contextPct == "number" ? l.contextPct : y > 0 ? f / y * 100 : 0, k = Math.max(0, Math.min(100, Math.round(h))), S = Math.max(k, Math.min(100, Math.round(s?.estimatedGhostPct ?? k))), d = l?.watermark ?? o?.watermark ?? "ok", m = d === "critical", w = d === "warn" || d === "high", B = m ? "is-critical" : w ? "is-warn" : "", c = Math.round(y * 0.7 / 1e3), x = Math.round(y * 0.9 / 1e3), T = m ? i(e, "wmCritical", { k: x }) : w ? i(e, "wmHigh", { k: c }) : i(e, "wmOk"), P = l?.ttlMaxSec ?? o?.cacheTtlSec ?? 300, M = l?.ttlRemainingSec ?? o?.estimatedTtlSec ?? 0, q = !!l?.isBusy, I = M > P * 0.4 ? "hot" : M > 0 ? "warm" : "cold", z = P > 0 ? Math.max(0, Math.min(100, Math.round(M / P * 100))) : 0, N = s?.idleSec ?? 0, G = q ? i(e, "ttlActiveBadge") : M > 0 ? i(e, "ttlLeftBadge", { rem: te(M) }) : N > 0 ? i(e, "ttlExpiredBadge", { idle: te(N) }) : i(e, "ttlColdBadge"), A = q ? i(e, "ttlActiveBar") : M > 0 ? M < 60 ? i(e, "ttlExpiringBar", { rem: te(M), total: te(P) }) : i(e, "ttlWarmBar", { rem: te(M), total: te(P) }) : N > 0 ? i(e, "ttlExpiredBar", { total: te(P), idle: te(N) }) : `0s / ${te(P)}`, b = p?.tokensKeptOut ?? 0, V = Math.round(p?.savingsPercent ?? 0), ne = p?.keptOutBytes ?? 0, F = typeof s?.cacheHitRatePct == "number" ? `${Math.round(s.cacheHitRatePct)}%` : "--", K = s?.bustCount ?? 0, re = s?.rePrefillWasteTokens ? me(s.rePrefillWasteTokens) : "0", _ = t.quota && "quota" in t.quota ? t.quota.quota : t.island?.quota, $ = _?.gemini ?? _?.thirdParty ?? null, J = typeof $?.fiveHour?.remainingPct == "number" ? Math.max(0, Math.min(100, Math.round($.fiveHour.remainingPct))) : null, ie = typeof $?.weekly?.remainingPct == "number" ? Math.max(0, Math.min(100, Math.round($.weekly.remainingPct))) : null, Z = $?.fiveHour?.resetAtMs ?? 0, Ne = $?.weekly?.resetAtMs ?? 0, g = J !== null || ie !== null, De = (L) => L === null ? "ok" : L <= 15 ? "critical" : L <= 35 ? "warn" : "ok", ce = t.popoutQuickBusyKind ? i(e, "popoutHandoffBusy") : t.popoutQuickCopyStatus === "error" ? i(e, "copyFailedBtn") : t.popoutQuickCopyStatus === "prompt" ? i(e, "handoffPromptCopiedBtn") : t.popoutQuickCopyStatus === "compact" ? i(e, "handoffCompactCopiedBtn") : t.popoutQuickCopyStatus === "brief" ? i(e, "copiedBtn") : !t.island?.activeConversationId && !t.lockedConversationId ? i(e, "popoutHandoffNoTarget") : "", be = k > 0 ? i(e, "ctxSynthActive", {
    pct: k,
    tok: me(b),
    rate: `${V}%`
  }) : i(e, "ctxSynthIdle", {
    tok: me(b),
    rate: `${V}%`
  }), O = t.resume?.sessionCheckpoint?.lastTest ?? t.resume?.sessionCheckpoint?.lastBuild ?? null, X = O && (!O.ok || O.outcome === "fail" || O.outcome === "timeout") ? O : null;
  let de = "", ue = i(e, "guidanceNoCheck");
  if (m)
    de = "is-danger", ue = i(e, "guidanceCritical");
  else if (O) {
    const L = O.checkKey || O.ruleId || O.command || "check";
    O.outcome === "pass" || O.ok ? (de = "is-ok", ue = i(e, "guidancePassNamed", { name: L })) : O.outcome === "timeout" ? (de = "is-warn", ue = i(e, "guidanceTimeout")) : (de = "is-danger", ue = i(e, "guidanceFailSingleCheck", {
      name: L
    }));
  }
  const se = s?.recentTurns ?? [], le = s?.compositionBreakdown ?? {}, _e = Object.values(le).reduce(
    (L, Y) => L + Number(Y || 0),
    0
  ), Be = I === "cold" ? i(e, "handoffWarmthCold") : I === "hot" || I === "warm" ? i(e, "handoffWarmthWarm") : i(e, "handoffWarmthDefault"), at = t.handoffCopyStatus === "brief" ? i(e, "copiedBtn") : t.handoffCopyStatus === "error" ? i(e, "copyFailedBtn") : i(e, "copyBriefBtn"), it = t.handoffCopyStatus === "prompt" ? i(e, "handoffPromptCopiedBtn") : i(e, "copyPromptBtn"), ot = t.handoffCopyStatus === "compact" ? i(e, "handoffCompactCopiedBtn") : i(e, "copyCompactBtn");
  return /* @__PURE__ */ a(
    "section",
    {
      id: "kv-cache-card",
      "data-band": "ctx",
      class: `card ${B}`,
      "aria-labelledby": "kv-card-heading",
      children: [
        /* @__PURE__ */ a("div", { class: "card-head", children: [
          /* @__PURE__ */ a("div", { class: "card-title-group", children: /* @__PURE__ */ a("h2", { id: "kv-card-heading", class: "card-title", children: i(e, "kvCardTitle") }) }),
          /* @__PURE__ */ a("div", { class: "card-actions", children: [
            /* @__PURE__ */ a("label", { class: "badge", title: i(e, "kvGlobalKeepaliveTip"), "data-popout-hide": "true", children: [
              /* @__PURE__ */ a("span", { children: i(e, "kvGlobalKeepaliveLabel") }),
              /* @__PURE__ */ a(
                "select",
                {
                  id: "kv-global-keepalive-select",
                  class: "kv-handoff-select",
                  disabled: !t.globalKeepaliveHydrated,
                  value: t.globalKeepaliveHydrated ? String(t.globalKeepaliveMax) : "",
                  title: i(e, "kvGlobalKeepaliveMaxTip"),
                  onChange: (L) => void n.setGlobalKeepalive(Number(L.target.value || 0)),
                  children: [
                    !t.globalKeepaliveHydrated && /* @__PURE__ */ a("option", { value: "", children: "--" }),
                    (t.globalKeepaliveHydrated && ![0, 1, 3, 5, 10, 20].includes(t.globalKeepaliveMax) ? [0, 1, 3, 5, 10, 20, t.globalKeepaliveMax].sort((L, Y) => L - Y) : [0, 1, 3, 5, 10, 20]).map((L) => /* @__PURE__ */ a("option", { value: String(L), children: L === 0 ? i(e, "stateOff") : `${L}×` }, L))
                  ]
                }
              )
            ] }),
            /* @__PURE__ */ a(
              "button",
              {
                id: "kv-ttl-notify-btn",
                type: "button",
                class: `toggle-chip ${t.ttlNotifyEnabled ? "is-on" : ""}`,
                "aria-pressed": t.ttlNotifyEnabled,
                title: i(e, "kvTtlNotifyTip"),
                onClick: () => void n.toggleTtlNotify(),
                "data-popout-hide": "true",
                children: [
                  i(e, "kvTtlNotifyLabel"),
                  ":",
                  " ",
                  i(e, t.ttlNotifyEnabled ? "stateOn" : "stateOff")
                ]
              }
            ),
            /* @__PURE__ */ a(
              "button",
              {
                id: "kv-handoff-btn",
                type: "button",
                class: "btn btn-sm",
                "aria-expanded": t.handoffOpen,
                title: i(e, "handoffTipDefault"),
                onClick: () => void n.toggleHandoffDrawer(),
                children: [
                  /* @__PURE__ */ a(va, {}),
                  /* @__PURE__ */ a("span", { children: i(e, "handoffBrief") })
                ]
              }
            )
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: `kv-spotlight ${B}`, children: [
          /* @__PURE__ */ a("div", { class: "kv-spotlight-top", children: [
            /* @__PURE__ */ a("div", { class: "kv-spotlight-metric", children: [
              /* @__PURE__ */ a("span", { class: "kv-spotlight-label", children: i(e, "kpiContext") }),
              /* @__PURE__ */ a("span", { id: "kv-ctx-tokens", class: "kv-hero-tokens tabular", children: [
                me(f),
                " / ",
                me(y)
              ] }),
              /* @__PURE__ */ a("span", { id: "kv-ctx-pct", class: "kv-ctx-pct tabular", children: [
                k,
                "%"
              ] })
            ] }),
            /* @__PURE__ */ a("div", { class: "kv-badges-row", children: [
              /* @__PURE__ */ a(
                "span",
                {
                  id: "kv-watermark-badge",
                  class: `badge ${m ? "is-danger" : w ? "is-warn" : "is-ok"}`,
                  children: T
                }
              ),
              s?.model && /* @__PURE__ */ a("span", { id: "kv-model-badge", class: "badge", children: s.model }),
              /* @__PURE__ */ a(
                "span",
                {
                  id: "kv-temp-badge",
                  class: `badge ${I === "hot" ? "is-ok" : I === "warm" ? "is-warn" : ""}`,
                  children: i(
                    e,
                    I === "hot" ? "tempHot" : I === "warm" ? "tempWarm" : "tempCold"
                  )
                }
              ),
              /* @__PURE__ */ a("span", { id: "kv-ttl-badge", class: "badge tabular", children: G })
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-dual-track", role: "progressbar", "aria-valuenow": k, "aria-valuemin": 0, "aria-valuemax": 100, children: [
            /* @__PURE__ */ a("div", { class: "kv-track-ghost", style: { width: `${S}%` } }),
            /* @__PURE__ */ a(
              "div",
              {
                class: `kv-track-fill ${B}`,
                style: { width: `${k}%` }
              }
            )
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-synth-note", children: be })
        ] }),
        /* @__PURE__ */ a("div", { id: "kv-guidance-bar", class: `kv-guidance-bar ${de}`, "data-popout-hide": "true", children: [
          /* @__PURE__ */ a("span", { children: ue }),
          /* @__PURE__ */ a("div", { class: "card-actions", children: [
            X && /* @__PURE__ */ a(
              "button",
              {
                id: "kv-guidance-error-btn",
                type: "button",
                class: "btn btn-sm",
                onClick: () => n.setErrorViewerOpen(!t.errorViewerOpen),
                children: i(e, t.errorViewerOpen ? "guidanceHideErrorBtn" : "guidanceViewErrorBtn")
              }
            ),
            m && /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                class: "btn btn-sm btn-warn",
                onClick: () => void n.toggleHandoffDrawer(),
                children: i(e, "guidanceCopyHandoffBtn")
              }
            )
          ] })
        ] }),
        t.errorViewerOpen && X && /* @__PURE__ */ a("div", { id: "kv-error-viewer", class: "kv-error-viewer", children: [
          /* @__PURE__ */ a("div", { class: "kv-handoff-header", children: [
            /* @__PURE__ */ a("div", { class: "kv-badges-row", children: [
              /* @__PURE__ */ a("span", { class: "badge is-danger", children: i(e, "errorBadgeLatest") }),
              (X.checkKey || X.command) && /* @__PURE__ */ a("span", { class: "badge", children: X.checkKey || X.command }),
              typeof X.exitCode == "number" && /* @__PURE__ */ a("span", { class: "badge tabular", children: i(e, "errorMetaExit", { code: X.exitCode }) })
            ] }),
            /* @__PURE__ */ a(
              "button",
              {
                id: "kv-error-close-btn",
                type: "button",
                class: "btn btn-sm btn-ghost",
                title: i(e, "errorViewerCloseTip"),
                onClick: () => n.setErrorViewerOpen(!1),
                children: /* @__PURE__ */ a(nn, {})
              }
            )
          ] }),
          /* @__PURE__ */ a("pre", { class: "kv-error-excerpt", children: X.failureExcerpt?.trim() || X.summary?.trim() || (typeof X.exitCode == "number" ? i(e, "errorViewerNoExcerpt", { code: X.exitCode }) : i(e, "errorViewerNoExcerptNoCode")) })
        ] }),
        /* @__PURE__ */ a(
          "div",
          {
            id: "kv-handoff-drawer",
            class: `kv-handoff-drawer ${t.handoffOpen ? "" : "hidden"}`,
            children: [
              /* @__PURE__ */ a("div", { class: "kv-handoff-header", children: [
                /* @__PURE__ */ a("div", { class: "kv-badges-row", children: [
                  /* @__PURE__ */ a("strong", { children: i(e, "handoffBrief") }),
                  t.handoffBrief?.truncated && /* @__PURE__ */ a("span", { class: "badge is-warn", children: i(e, "handoffTruncated") })
                ] }),
                /* @__PURE__ */ a("div", { class: "card-actions", children: [
                  /* @__PURE__ */ a(
                    "button",
                    {
                      id: "kv-handoff-refresh-btn",
                      type: "button",
                      class: "btn btn-sm",
                      disabled: t.handoffLoading,
                      title: i(e, "handoffRefreshTip"),
                      onClick: () => void n.loadHandoffBrief(),
                      children: [
                        /* @__PURE__ */ a(Ft, {}),
                        /* @__PURE__ */ a("span", { children: i(e, "refreshBtn") })
                      ]
                    }
                  ),
                  /* @__PURE__ */ a(
                    "button",
                    {
                      id: "kv-handoff-close-btn",
                      type: "button",
                      class: "btn btn-sm btn-ghost",
                      title: i(e, "handoffCloseTip"),
                      onClick: () => n.closeHandoffDrawer(),
                      children: /* @__PURE__ */ a(nn, {})
                    }
                  )
                ] })
              ] }),
              /* @__PURE__ */ a("div", { class: "kv-handoff-warmth", children: Be }),
              /* @__PURE__ */ a("div", { class: "kv-handoff-controls", children: [
                /* @__PURE__ */ a("label", { for: "kv-handoff-greeting", children: i(e, "handoffGreetingLabel") }),
                /* @__PURE__ */ a(
                  "select",
                  {
                    id: "kv-handoff-greeting",
                    class: "kv-handoff-select",
                    value: t.handoffGreeting.mode,
                    title: i(e, "handoffGreetingTip"),
                    onChange: (L) => n.setHandoffGreetingMode(
                      L.target.value
                    ),
                    children: [
                      /* @__PURE__ */ a("option", { value: "baby", children: i(e, "handoffGreetingBaby") }),
                      /* @__PURE__ */ a("option", { value: "partner", children: i(e, "handoffGreetingPartner") }),
                      /* @__PURE__ */ a("option", { value: "wingman", children: i(e, "handoffGreetingWingman") }),
                      /* @__PURE__ */ a("option", { value: "none", children: i(e, "handoffGreetingNone") }),
                      /* @__PURE__ */ a("option", { value: "custom", children: i(e, "handoffGreetingCustom") })
                    ]
                  }
                ),
                t.handoffGreeting.mode === "custom" && /* @__PURE__ */ a(
                  "input",
                  {
                    id: "kv-handoff-greeting-custom",
                    type: "text",
                    class: "kv-handoff-input",
                    maxLength: 24,
                    placeholder: i(e, "handoffGreetingCustomPlaceholder"),
                    title: i(e, "handoffGreetingCustomTip"),
                    value: t.handoffGreeting.custom,
                    onInput: (L) => n.setHandoffGreetingCustom(L.target.value)
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "kv-handoff-copy-btn",
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    disabled: !t.handoffBrief?.markdown,
                    title: i(e, "handoffCopyTip"),
                    onClick: () => void n.copyHandoffBrief(),
                    children: at
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "kv-handoff-copy-prompt-btn",
                    type: "button",
                    class: "btn btn-sm",
                    disabled: !t.handoffBrief,
                    title: i(e, "handoffPromptTip"),
                    onClick: () => void n.copyHandoffPrompt(),
                    children: it
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "kv-handoff-copy-compact-btn",
                    type: "button",
                    class: "btn btn-sm",
                    disabled: !t.handoffBrief,
                    title: i(e, "handoffCompactTip"),
                    onClick: () => void n.copyCompactCommand(),
                    children: ot
                  }
                )
              ] }),
              /* @__PURE__ */ a("pre", { id: "kv-handoff-preview", class: "kv-handoff-preview", children: t.handoffLoading ? i(e, "handoffGeneratingBody") : t.handoffError ? i(e, "handoffFailBody", { msg: t.handoffError }) : t.handoffBrief?.markdown || i(e, "handoffPlaceholder") })
            ]
          }
        ),
        /* @__PURE__ */ a("div", { id: "kv-ttl-bar", class: "kv-ttl-box", children: [
          /* @__PURE__ */ a("div", { class: "kv-ttl-head", children: [
            /* @__PURE__ */ a("span", { children: [
              /* @__PURE__ */ a("strong", { children: i(e, "ttlBarLabel") }),
              " · ",
              /* @__PURE__ */ a("span", { class: "tabular", children: A })
            ] }),
            /* @__PURE__ */ a(
              "button",
              {
                id: "kv-warm-now-btn",
                type: "button",
                class: "btn btn-sm",
                disabled: t.warmPending,
                onClick: () => void n.warmCacheNow(),
                children: i(e, t.warmPending ? "kvWarmPendingBtn" : "kvWarmNowBtn")
              }
            )
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-ttl-track", children: /* @__PURE__ */ a(
            "div",
            {
              class: `kv-ttl-fill ${M <= 0 ? "is-cold" : M < 60 ? "is-warn" : ""}`,
              style: { width: `${z}%` }
            }
          ) })
        ] }),
        t.isPopoutWindow && t.popoutShowQuota && /* @__PURE__ */ a(
          "button",
          {
            id: "popout-quota-strip",
            type: "button",
            class: `popout-quota-strip ${g ? "" : "hidden"}`,
            "aria-label": i(e, "quotaClickRefreshTip"),
            title: i(e, "quotaClickRefreshTip"),
            onClick: () => void n.refreshQuota(),
            children: [
              /* @__PURE__ */ a("div", { class: "popout-quota-col", "data-level": De(J), children: [
                /* @__PURE__ */ a("div", { class: "popout-quota-head", children: [
                  /* @__PURE__ */ a("span", { class: "popout-quota-label", children: i(e, "quota5hShort") }),
                  /* @__PURE__ */ a("span", { class: "popout-quota-val tabular", children: [
                    J !== null ? `${J}%` : "--",
                    Z > 0 ? ` · ${Ze(Z, J ?? 0, e)}` : ""
                  ] })
                ] }),
                /* @__PURE__ */ a("span", { class: "popout-quota-track", children: /* @__PURE__ */ a("span", { class: "popout-quota-fill", style: { width: `${J ?? 0}%` } }) })
              ] }),
              /* @__PURE__ */ a("div", { class: "popout-quota-col", "data-level": De(ie), children: [
                /* @__PURE__ */ a("div", { class: "popout-quota-head", children: [
                  /* @__PURE__ */ a("span", { class: "popout-quota-label", children: i(e, "quotaWkShort") }),
                  /* @__PURE__ */ a("span", { class: "popout-quota-val tabular", children: [
                    ie !== null ? `${ie}%` : "--",
                    Ne > 0 ? ` · ${Ze(Ne, ie ?? 0, e)}` : ""
                  ] })
                ] }),
                /* @__PURE__ */ a("span", { class: "popout-quota-track", children: /* @__PURE__ */ a("span", { class: "popout-quota-fill", style: { width: `${ie ?? 0}%` } }) })
              ] })
            ]
          }
        ),
        t.isPopoutWindow && /* @__PURE__ */ a("div", { id: "popout-handoff-bar", class: "popout-handoff-bar", children: [
          /* @__PURE__ */ a("div", { class: "popout-handoff-actions", children: [
            /* @__PURE__ */ a(
              "button",
              {
                id: "popout-copy-prompt-btn",
                type: "button",
                class: "btn btn-sm btn-primary",
                disabled: !!t.popoutQuickBusyKind,
                title: i(e, "popoutCopyPromptTip"),
                onClick: () => void n.quickCopyPopoutHandoff("prompt"),
                children: i(e, "popoutCopyPromptBtn")
              }
            ),
            /* @__PURE__ */ a(
              "button",
              {
                id: "popout-copy-brief-btn",
                type: "button",
                class: "btn btn-sm",
                disabled: !!t.popoutQuickBusyKind,
                title: i(e, "popoutCopyBriefTip"),
                onClick: () => void n.quickCopyPopoutHandoff("brief"),
                children: i(e, "popoutCopyBriefBtn")
              }
            ),
            /* @__PURE__ */ a(
              "button",
              {
                id: "popout-copy-compact-btn",
                type: "button",
                class: "btn btn-sm",
                disabled: !!t.popoutQuickBusyKind,
                title: i(e, "popoutCopyCompactTip"),
                onClick: () => void n.quickCopyPopoutHandoff("compact"),
                children: i(e, "popoutCopyCompactBtn")
              }
            )
          ] }),
          /* @__PURE__ */ a("div", { class: "popout-handoff-footer", children: [
            /* @__PURE__ */ a(
              "button",
              {
                id: "popout-preview-toggle-btn",
                type: "button",
                class: "popout-preview-toggle",
                "aria-expanded": t.handoffOpen,
                onClick: () => void n.toggleHandoffDrawer(),
                children: i(e, t.handoffOpen ? "popoutPreviewHide" : "popoutPreviewShow")
              }
            ),
            ce && /* @__PURE__ */ a("span", { id: "popout-handoff-status", class: "popout-handoff-status", role: "status", children: ce })
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "kv-kpi-grid", children: [
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiCacheHit") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-hit", class: "kv-kpi-value tabular", children: F }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: se.length > 0 ? `${se.length} turns` : i(e, "noTranscriptUsage") })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiGuardSaved") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-saved", class: "kv-kpi-value tabular", children: me(b) }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: [
              i(e, "guardSavedSub", { rate: `${V}%` }),
              " · ",
              Q(ne)
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiCacheBusts") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-busts", class: "kv-kpi-value tabular", children: K }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub", children: s?.latestBustReason || i(e, "bustAwaiting") })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiRePrefillWaste") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-waste", class: "kv-kpi-value tabular", children: re }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub", children: i(e, "ttlBarLabel") })
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "kv-subgrid", "data-popout-hide": "true", children: [
          _e > 0 && /* @__PURE__ */ a(ke, { children: [
            /* @__PURE__ */ a("div", { class: "kv-ttl-head", children: /* @__PURE__ */ a("strong", { children: i(e, "compTitle") }) }),
            /* @__PURE__ */ a("div", { class: "kv-comp-bar", children: on.map((L) => {
              const Y = Number(le[L.key] ?? 0);
              if (Y <= 0) return null;
              const pe = Math.max(2, Math.round(Y / _e * 100));
              return /* @__PURE__ */ a(
                "div",
                {
                  class: `kv-comp-seg-${L.key}`,
                  style: { width: `${pe}%` },
                  title: `${L.label}: ${me(Y)}`
                },
                L.key
              );
            }) }),
            /* @__PURE__ */ a("div", { class: "kv-comp-legend", children: on.map((L) => {
              const Y = Number(le[L.key] ?? 0);
              return Y <= 0 ? null : /* @__PURE__ */ a("span", { class: "kv-comp-legend-item tabular", children: [
                /* @__PURE__ */ a("span", { class: `kv-comp-dot kv-comp-seg-${L.key}`, "aria-hidden": "true" }),
                /* @__PURE__ */ a("span", { children: [
                  L.label,
                  " ",
                  me(Y)
                ] })
              ] }, L.key);
            }) })
          ] }),
          se.length > 0 && /* @__PURE__ */ a("div", { children: [
            /* @__PURE__ */ a("div", { class: "kv-ttl-head", children: /* @__PURE__ */ a("span", { children: i(e, t.palette === "sakura" ? "turnsLegendSakura" : "turnsLegend") }) }),
            /* @__PURE__ */ a("div", { class: "kv-turns-strip", children: se.slice(-24).map((L, Y) => {
              const pe = Math.max(0, Math.min(100, Math.round(L.cacheHitPct ?? 0))), rt = L.busted ? "kv-turn-bar is-bust" : pe >= 85 ? "kv-turn-bar" : "kv-turn-bar is-mid";
              return /* @__PURE__ */ a(
                "div",
                {
                  class: rt,
                  style: { height: `${Math.max(18, pe)}%` },
                  title: `Turn ${Y + 1}: ${pe}%`
                },
                Y
              );
            }) })
          ] })
        ] })
      ]
    }
  );
}
const mt = 4400;
function wa({ state: t, store: n }) {
  const { locale: e } = t, o = t.safety?.audit, s = o?.status ?? t.safety?.status ?? "not_detected", l = o?.precheckCalls ?? 0, p = o?.heavyCalls ?? 0, f = p > 0 ? Math.round((o?.heavyCharsTotal ?? 0) / p / 1e3) : 0, y = o?.rateLimit429Count ?? 0, h = o?.fallbackEscalationCount ?? 0, k = o?.stage1Total ?? 0, S = o?.recognizedLines ?? 0, d = o?.bytesScanned ?? 0, m = Math.min(100, Math.round(l / mt * 100));
  let w = "badge", B = i(e, "safetyBadgeNotDetected"), c = i(e, "safetyInlineNotDetected");
  return s === "disabled" ? (B = i(e, "safetyBadgeDisabled"), c = i(e, "safetyInlineDisabled")) : s === "no_events" || s === "no_safety_events" ? (w = "badge is-ok", B = i(e, "safetyBadgeNoEvents"), c = i(e, "safetyInlineNoEvents", { bytes: Q(d) })) : s === "ok" ? (w = "badge is-ok", B = i(e, "safetyBadgeOk"), c = i(e, "safetyInlineOk", {
    pre: l,
    lim: mt,
    heavy: p
  })) : s === "warn" || s === "near_limit" ? (w = "badge is-warn", B = i(e, "safetyBadgeWarn"), c = i(e, "safetyInlineWarn", {
    pre: l,
    lim: mt,
    pct: m
  })) : s === "burst" || s === "heavy_burst" ? (w = "badge is-warn", B = i(e, "safetyBadgeBurst"), c = i(e, "safetyInlineBurst", { heavy: p })) : (s === "avalanche" || s === "429_avalanche") && (w = "badge is-danger", B = i(e, "safetyBadgeAvalanche"), c = i(e, "safetyInlineAvalanche", {
    c429: y + h,
    heavy: p
  })), /* @__PURE__ */ a(
    "section",
    {
      id: "safety-audit-card",
      "data-band": "safety",
      class: "card",
      "aria-label": i(e, "safetyCardRegionLabel"),
      "data-popout-hide": "true",
      children: [
        /* @__PURE__ */ a("div", { class: "safety-summary-strip", children: [
          /* @__PURE__ */ a("div", { class: "card-title-group", children: [
            /* @__PURE__ */ a("h2", { class: "card-title", children: i(e, "safetyCardTitle") }),
            /* @__PURE__ */ a("span", { id: "safety-status-badge", class: w, children: B }),
            /* @__PURE__ */ a("span", { id: "safety-inline-msg", class: "safety-inline-msg", children: c })
          ] }),
          /* @__PURE__ */ a("div", { class: "card-actions", children: [
            /* @__PURE__ */ a(
              "button",
              {
                id: "safety-refresh-btn",
                type: "button",
                class: "btn btn-sm",
                disabled: t.safetyRefreshing,
                title: i(e, "safetyRefreshTip"),
                onClick: () => void n.refreshSafetyAudit(),
                children: /* @__PURE__ */ a(Ft, {})
              }
            ),
            /* @__PURE__ */ a(
              "button",
              {
                id: "safety-details-toggle-btn",
                type: "button",
                class: "btn btn-sm",
                "aria-expanded": t.safetyDetailsOpen,
                onClick: () => n.toggleSafetyDetails(),
                children: i(e, t.safetyDetailsOpen ? "safetyHideBtn" : "safetyDetailsBtn")
              }
            )
          ] })
        ] }),
        /* @__PURE__ */ a(
          "div",
          {
            id: "safety-details-body",
            class: `safety-details ${t.safetyDetailsOpen ? "" : "hidden"}`,
            children: [
              /* @__PURE__ */ a("div", { class: "safety-kpi-grid", children: [
                /* @__PURE__ */ a("div", { class: "safety-kpi-card", title: i(e, "safetyKpiPrecheckTip"), children: [
                  /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "safetyKpiPrecheck") }),
                  /* @__PURE__ */ a("span", { id: "safety-kpi-precheck", class: "kv-kpi-value tabular", children: l }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, m >= 75 ? "safetyPreSubWarn" : "safetyPreSubOk", {
                    pct: m
                  }) })
                ] }),
                /* @__PURE__ */ a("div", { class: "safety-kpi-card", title: i(e, "safetyKpiHeavyTip"), children: [
                  /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "safetyKpiHeavy") }),
                  /* @__PURE__ */ a("span", { id: "safety-kpi-heavy", class: "kv-kpi-value tabular", children: i(e, "safetyHeavyCountFmt", { count: p }) }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, "safetyAvgCharsFmt", { avgK: f }) })
                ] }),
                /* @__PURE__ */ a("div", { class: "safety-kpi-card", title: i(e, "safetyKpiHiddenTip"), children: [
                  /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "safetyKpiHidden") }),
                  /* @__PURE__ */ a("span", { id: "safety-kpi-hidden", class: "kv-kpi-value tabular", children: k }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, "safetyReqsFmt", { lines: S }) })
                ] }),
                /* @__PURE__ */ a("div", { class: "safety-kpi-card", title: i(e, "safetyKpi429Tip"), children: [
                  /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "safetyKpi429") }),
                  /* @__PURE__ */ a("span", { id: "safety-kpi-429", class: "kv-kpi-value tabular", children: y }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, "safety429SubFmt", { esc: h }) })
                ] })
              ] }),
              o?.truncatedRestart && /* @__PURE__ */ a("div", { class: "safety-advice", children: i(e, "safetyRestartNote") }),
              /* @__PURE__ */ a("div", { class: "card-actions", children: [
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "safety-handoff-btn",
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    title: i(e, "safetyHandoffTip"),
                    onClick: () => void n.toggleHandoffDrawer(),
                    children: i(e, "safetyHandoffBtn")
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "safety-copy-btn",
                    type: "button",
                    class: "btn btn-sm",
                    title: i(e, "safetyCopyReportTip"),
                    onClick: () => void n.copySafetyRedactedEvidence(),
                    children: t.safetyCopyStatus === "copied" ? i(e, "safetyCopied") : t.safetyCopyStatus === "error" ? i(e, "safetyCopyFailed") : i(e, "safetyCopyReportBtn")
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "safety-burn-alert-btn",
                    type: "button",
                    class: `toggle-chip ${t.safetyBurnAlertEnabled ? "is-on" : ""}`,
                    "aria-pressed": t.safetyBurnAlertEnabled,
                    title: i(e, "safetyNotifyTip"),
                    onClick: () => void n.toggleSafetyBurnAlert(),
                    children: i(e, t.safetyBurnAlertEnabled ? "safetyNotifyOn" : "safetyNotifyOff")
                  }
                )
              ] })
            ]
          }
        )
      ]
    }
  );
}
function Ca({ state: t }) {
  const { locale: n } = t, e = t.stats?.stats, o = e?.totalRawBytes ?? 0, s = e?.totalReturnedBytes ?? 0, l = e?.keptOutBytes ?? Math.max(0, o - s), p = Math.max(0, Math.min(100, Math.round(e?.savingsPercent ?? 0))), f = o > 0 ? Math.max(0, 100 - p) : 0, y = e?.tokensKeptOut ?? 0, h = e?.chunksCount ?? 0, k = e?.sourcesCount ?? 0;
  return /* @__PURE__ */ a(
    "section",
    {
      id: "savings-breakdown-card",
      "data-band": "savings",
      class: "card",
      "aria-labelledby": "savings-heading",
      "data-popout-hide": "true",
      children: [
        /* @__PURE__ */ a("div", { class: "card-head", children: /* @__PURE__ */ a("div", { class: "card-title-group", children: [
          /* @__PURE__ */ a("h2", { id: "savings-heading", class: "card-title", children: i(n, "navSavings") }),
          /* @__PURE__ */ a("span", { id: "savings-pct-badge", class: "badge is-ok tabular", children: i(n, "pctSaved", { rate: `${p}%` }) })
        ] }) }),
        /* @__PURE__ */ a("div", { class: "savings-progress-wrap", title: i(n, "savingsBarTip"), children: [
          /* @__PURE__ */ a("div", { class: "savings-progress-labels", children: [
            /* @__PURE__ */ a("span", { children: [
              i(n, "contextSaved"),
              ": ",
              /* @__PURE__ */ a("strong", { children: Q(l) })
            ] }),
            /* @__PURE__ */ a("span", { children: [
              i(n, "returnedTip"),
              ": ",
              /* @__PURE__ */ a("strong", { children: Q(s) })
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "savings-dual-track", children: [
            /* @__PURE__ */ a(
              "div",
              {
                id: "savings-kept-bar",
                class: "savings-saved-fill",
                style: { width: `${p}%` },
                title: `${i(n, "keptOutTip")}: ${Q(l)}`
              }
            ),
            /* @__PURE__ */ a(
              "div",
              {
                id: "savings-used-bar",
                class: "savings-used-fill",
                style: { width: `${f}%` },
                title: `${i(n, "returnedTip")}: ${Q(s)}`
              }
            )
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "metrics-grid", children: [
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricReductionTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricReductionTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-reduction-rate", class: "metric-tile-val tabular", children: [
              p,
              "%"
            ] }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "metricReductionDesc") })
          ] }),
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricTokensTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricTokensTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-tokens-saved", class: "metric-tile-val tabular", children: [
              "~",
              me(y)
            ] }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: [
              i(n, "metricTokensDescPrefix"),
              " ",
              Q(l)
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricFilteredTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricFilteredTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-data-filtered", class: "metric-tile-val tabular", children: [
              Q(o),
              " → ",
              Q(s)
            ] }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "metricFilteredDesc") })
          ] }),
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricChunksTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricChunksTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-search-chunks", class: "metric-tile-val tabular", children: h }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: k === 1 ? i(n, "inSourcesOne") : i(n, "inSourcesMany", { n: k }) })
          ] })
        ] })
      ]
    }
  );
}
function Ta(t) {
  if (!t) return "";
  const n = t.replace(/\\/g, "/").split("/").filter(Boolean);
  return n.length <= 3 ? n.join("/") : n.slice(-3).join("/");
}
function Sa({ state: t, store: n }) {
  const { locale: e } = t, o = t.resume?.recentSources ?? [], s = (t.resume?.recentEvents ?? []).filter(
    (f) => f.kind === "interception" || f.kind === "cli_filter" || f.kind === "dedup"
  ), l = t.scope === "app" ? "purgeAppBtn" : t.scope === "lifetime" ? "purgeLifetimeBtn" : "purgeConvBtn", p = t.scope === "app" ? "purgeAppTip" : t.scope === "lifetime" ? "purgeLifetimeTip" : "purgeConvTip";
  return /* @__PURE__ */ a(
    "section",
    {
      id: "search-inspector-card",
      "data-band": "search",
      class: "card",
      "data-popout-hide": "true",
      children: [
        /* @__PURE__ */ a("div", { class: "card-head", children: [
          /* @__PURE__ */ a("div", { class: "card-title-group", children: /* @__PURE__ */ a("h2", { class: "card-title", children: i(e, "searchTitle") }) }),
          /* @__PURE__ */ a("span", { class: "muted-note", children: i(e, "searchSubtitle") })
        ] }),
        /* @__PURE__ */ a("div", { class: "input-row", children: [
          /* @__PURE__ */ a(
            "input",
            {
              id: "search-input",
              type: "text",
              class: "text-input",
              placeholder: i(e, "searchPlaceholder"),
              value: t.searchQuery,
              onInput: (f) => n.setSearchQuery(f.target.value),
              onKeyDown: (f) => {
                f.key === "Enter" && !f.isComposing && n.executeSearch();
              }
            }
          ),
          /* @__PURE__ */ a(
            "button",
            {
              id: "search-submit-btn",
              "data-testid": "search-submit",
              type: "button",
              class: "btn btn-primary",
              onClick: () => void n.executeSearch(),
              children: i(e, "searchBtn")
            }
          )
        ] }),
        /* @__PURE__ */ a("div", { id: "search-results", class: "search-results", children: [
          t.searchLoading && /* @__PURE__ */ a("div", { class: "muted-note", children: i(e, t.searchMode === "chunks" ? "loadingChunks" : "searchingFts") }),
          !t.searchLoading && t.searchError && /* @__PURE__ */ a("div", { class: "muted-note val-danger", children: i(e, "searchFailed", { msg: t.searchError }) }),
          !t.searchLoading && !t.searchError && t.searchMode === "search" && t.searchHits.length === 0 && /* @__PURE__ */ a("div", { class: "muted-note", children: i(e, "noMatchingChunks") }),
          !t.searchLoading && !t.searchError && t.searchMode === "search" && t.searchHits.map((f, y) => {
            const h = f.snippet || "", k = h.length > 260 ? `${h.slice(0, 260)}...` : h;
            return /* @__PURE__ */ a("div", { class: "result-item", children: [
              /* @__PURE__ */ a("div", { class: "result-head", children: [
                /* @__PURE__ */ a("span", { class: "result-title", children: f.title || f.sourceId }),
                /* @__PURE__ */ a("span", { class: "result-badge", children: [
                  "RRF: ",
                  Number(f.rrfScore) || 0
                ] })
              ] }),
              /* @__PURE__ */ a("div", { class: "result-body", children: k })
            ] }, `${f.sourceId}-${f.ord}-${y}`);
          }),
          !t.searchLoading && !t.searchError && t.searchMode === "chunks" && t.searchChunks.map((f, y) => {
            const h = typeof f.body == "string" ? f.body : String(f.body ?? ""), k = h.length > 380 ? `${h.slice(0, 380)}...` : h;
            return /* @__PURE__ */ a("div", { class: "result-item", children: [
              /* @__PURE__ */ a("div", { class: "result-head", children: [
                /* @__PURE__ */ a("span", { class: "result-title", children: [
                  f.title || t.searchChunksLabel,
                  " [",
                  i(e, "chunkLabel", { i: y + 1, total: t.searchChunks.length }),
                  "]"
                ] }),
                /* @__PURE__ */ a("span", { class: "result-badge", children: [
                  h.length,
                  " B"
                ] })
              ] }),
              /* @__PURE__ */ a("div", { class: "result-body", children: k })
            ] }, `${f.ord}-${y}`);
          })
        ] }),
        /* @__PURE__ */ a("div", { id: "recent-sources-section", class: "health-divider", children: [
          /* @__PURE__ */ a("div", { class: "card-head", children: [
            /* @__PURE__ */ a("span", { class: "card-title", children: i(e, "recentSourcesTitle") }),
            /* @__PURE__ */ a(
              "button",
              {
                id: "purge-btn",
                type: "button",
                class: "btn btn-danger-ghost btn-sm",
                disabled: t.purgeLoading,
                title: i(e, p),
                onClick: () => void n.purgeScope(),
                children: i(e, l)
              }
            )
          ] }),
          t.purgeError && /* @__PURE__ */ a("div", { class: "muted-note val-danger", children: t.purgeError }),
          /* @__PURE__ */ a("div", { id: "sources-list", class: "sources-list", children: [
            !t.resume && /* @__PURE__ */ a("div", { class: "muted-note", children: i(e, "loadingSources") }),
            t.resume && s.length === 0 && o.length === 0 && /* @__PURE__ */ a("div", { class: "muted-note", children: i(e, "noSourcesView") }),
            s.map((f) => {
              const y = f.kind === "cli_filter", h = f.kind === "dedup", k = y ? "is-filter" : h ? "is-dedup" : "is-block", S = y ? "source-action-filter" : h ? "source-action-dedup" : "source-action-block", d = y ? i(e, "filteredPrefix", { key: f.key || "cli" }) : h ? i(e, "dedupPrefix", { tool: f.tool || "" }) : i(e, "blockedPrefix", { tool: f.tool || "" }), m = Math.max(0, Number(f.sandboxBytes || 0) - Number(f.returnedBytes || 0));
              return /* @__PURE__ */ a("div", { class: "source-row", children: [
                /* @__PURE__ */ a("div", { class: "source-left", children: [
                  /* @__PURE__ */ a("span", { class: `source-dot ${k}`, "aria-hidden": "true" }),
                  /* @__PURE__ */ a("span", { class: "truncate", children: [
                    /* @__PURE__ */ a("span", { class: S, children: d }),
                    " ",
                    /* @__PURE__ */ a("span", { children: Ta(f.path || f.tool || "") })
                  ] })
                ] }),
                /* @__PURE__ */ a("div", { class: "source-right tabular", children: [
                  /* @__PURE__ */ a("span", { class: S, children: Q(m) }),
                  /* @__PURE__ */ a("span", { class: "muted-note", children: i(e, "savedWord") })
                ] })
              ] }, `ev-${f.seq}`);
            }),
            o.map((f) => {
              const y = i(e, f.chunkCount === 1 ? "chunkOne" : "chunkMany");
              return /* @__PURE__ */ a(
                "button",
                {
                  type: "button",
                  class: "source-row is-clickable",
                  "data-source-id": f.id,
                  "data-source-label": f.label,
                  title: i(e, "clickToInspectSource", { label: f.label }),
                  onClick: () => void n.inspectSource(f.id, f.label),
                  children: [
                    /* @__PURE__ */ a("span", { class: "source-left", children: [
                      /* @__PURE__ */ a("span", { class: "source-dot is-index", "aria-hidden": "true" }),
                      /* @__PURE__ */ a("span", { class: "truncate", children: f.label })
                    ] }),
                    /* @__PURE__ */ a("span", { class: "source-right tabular", children: [
                      /* @__PURE__ */ a("span", { children: Q(f.bytesTotal) }),
                      /* @__PURE__ */ a("span", { class: "muted-note", children: [
                        "(",
                        f.chunkCount,
                        " ",
                        y,
                        ")"
                      ] })
                    ] })
                  ]
                },
                f.id
              );
            })
          ] })
        ] })
      ]
    }
  );
}
const At = "agy-dart-ui-theme", Pt = "agy-dart-ui-palette", nt = [
  "macaron",
  "sakura",
  "unit00",
  "kairos",
  "pandora",
  "echo3",
  "candy",
  "classic"
], _a = ["auto", "light", "mocha"];
function Ot(t) {
  const n = String(t ?? "").trim().toLowerCase();
  return nt.includes(n) ? n : "macaron";
}
function Ht(t) {
  const n = String(t ?? "").trim().toLowerCase();
  return n === "light" || n === "mocha" || n === "auto" ? n : "auto";
}
function Xe(t, n) {
  if (t === "mocha") return "mocha";
  if (t === "light") return "light";
  try {
    const e = n ?? (typeof window < "u" && typeof window.matchMedia == "function" ? (o) => window.matchMedia(o) : void 0);
    if (e && e("(prefers-color-scheme: dark)").matches)
      return "mocha";
  } catch {
  }
  return "light";
}
function Ba(t, n, e = !1) {
  const o = Ot(t), s = n === "mocha";
  switch (o) {
    case "classic":
      return s ? "#09090f" : e ? "#eef2f6" : "#ffffff";
    case "sakura":
      return s ? "#1A0E14" : "#FFF5F8";
    case "unit00":
      return s ? "#0A141E" : "#F8FCFF";
    case "kairos":
      return s ? "#0E1117" : "#E9EDF3";
    case "pandora":
      return s ? "#14171D" : "#EDE1C5";
    case "echo3":
      return s ? "#0A0B1E" : "#E4EEF6";
    case "candy":
      return s ? "#111520" : "#F4F4F0";
    case "macaron":
    default:
      return s ? "#0F1116" : "#F4F4F0";
  }
}
function xa(t = typeof document < "u" ? document : null, n = typeof localStorage < "u" ? localStorage : null) {
  const e = t?.documentElement?.getAttribute("data-saved-theme-mode")?.trim().toLowerCase() ?? "";
  if (e === "light" || e === "mocha" || e === "auto")
    return e;
  try {
    if (n)
      return Ht(n.getItem(At));
  } catch {
  }
  return "auto";
}
function Ea(t = typeof document < "u" ? document : null, n = typeof localStorage < "u" ? localStorage : null) {
  const e = t?.documentElement?.getAttribute("data-saved-palette")?.trim().toLowerCase() ?? "";
  if (nt.includes(e))
    return e;
  try {
    if (n)
      return Ot(n.getItem(Pt));
  } catch {
  }
  return "macaron";
}
function Ve(t, n = {}) {
  const e = Ht(t), o = Xe(e, n.matchMediaFn), s = n.doc !== void 0 ? n.doc : typeof document < "u" ? document : null, l = n.storage !== void 0 ? n.storage : typeof localStorage < "u" ? localStorage : null, p = s?.documentElement;
  if (p && (p.dataset.themeMode = e, p.setAttribute("data-theme", o), (n.persist || p.getAttribute("data-saved-theme-mode")) && p.setAttribute("data-saved-theme-mode", e)), n.persist)
    try {
      l?.setItem(At, e);
    } catch {
    }
  return { themeMode: e, effectiveTheme: o };
}
function St(t, n = {}) {
  const e = Ot(t), o = n.doc !== void 0 ? n.doc : typeof document < "u" ? document : null, s = n.storage !== void 0 ? n.storage : typeof localStorage < "u" ? localStorage : null, l = o?.documentElement;
  if (l && (l.setAttribute("data-palette", e), (n.persist || l.getAttribute("data-saved-palette")) && l.setAttribute("data-saved-palette", e)), n.persist)
    try {
      s?.setItem(Pt, e);
    } catch {
    }
  return e;
}
function Te(t, n, e = typeof document < "u" ? document : null) {
  const o = e?.documentElement?.getAttribute("data-popout") === "1", s = Ba(t, n, o);
  if (e) {
    let l = e.getElementById("theme-color-meta") ?? e.querySelector('meta[name="theme-color"]');
    !l && e.head && (l = e.createElement("meta"), l.id = "theme-color-meta", l.setAttribute("name", "theme-color"), e.head.appendChild(l)), l?.setAttribute("content", s);
  }
  return s;
}
function La(t = {}) {
  const n = t.doc !== void 0 ? t.doc : typeof document < "u" ? document : null, e = t.storage !== void 0 ? t.storage : typeof localStorage < "u" ? localStorage : null, o = t.win !== void 0 ? t.win : typeof window < "u" ? window : null;
  let s = xa(n, e), l = Ea(n, e);
  try {
    const h = t.search ?? o?.location?.search ?? "", k = new URLSearchParams(h);
    if (k.get("popout") === "1" && k.get("frameless") === "1") {
      const S = k.get("theme")?.trim().toLowerCase();
      (S === "light" || S === "mocha") && (s = S);
      const d = k.get("palette")?.trim().toLowerCase();
      d && nt.includes(d) && (l = d);
    }
  } catch {
  }
  const p = o && typeof o.matchMedia == "function" ? (h) => o.matchMedia(h) : void 0, { effectiveTheme: f } = Ve(s, { doc: n, storage: e, matchMediaFn: p });
  St(l, { doc: n, storage: e }), Te(l, f, n);
  const y = [];
  if (o && typeof o.addEventListener == "function") {
    const h = (k) => {
      if (k.key === Pt && k.newValue) {
        l = St(k.newValue, { doc: n, storage: e });
        const S = Xe(s, p);
        Te(l, S, n), t.onChange?.({ themeMode: s, effectiveTheme: S, palette: l });
      } else if (k.key === At && k.newValue) {
        const S = Ve(k.newValue, { doc: n, storage: e, matchMediaFn: p });
        s = S.themeMode, Te(l, S.effectiveTheme, n), t.onChange?.({ themeMode: s, effectiveTheme: S.effectiveTheme, palette: l });
      }
    };
    if (o.addEventListener("storage", h), y.push(() => o.removeEventListener("storage", h)), typeof o.matchMedia == "function") {
      const k = o.matchMedia("(prefers-color-scheme: dark)"), S = () => {
        if (Ht(n?.documentElement?.dataset.themeMode ?? s) === "auto") {
          const m = Ve("auto", { doc: n, storage: e, matchMediaFn: p });
          Te(l, m.effectiveTheme, n), t.onChange?.({ themeMode: m.themeMode, effectiveTheme: m.effectiveTheme, palette: l });
        }
      };
      typeof k.addEventListener == "function" && (k.addEventListener("change", S), y.push(() => k.removeEventListener("change", S)));
    }
  }
  return () => {
    for (const h of y) h();
  };
}
const Nn = "agy-dart-handoff-greeting", rn = ["baby", "partner", "wingman", "none", "custom"], Ma = 24, Ia = {
  baby: { zh: "宝宝", en: "Sweetie" },
  partner: { zh: "伙伴", en: "Partner" },
  wingman: { zh: "战友", en: "Wingman" }
}, sn = /^[\s,，、:：!！?？。.\-—~～]+|[\s,，、:：!！?？。.\-—~～]+$/g, Fa = /\[REDACTED:[A-Z0-9_]+\]/, Aa = [
  { re: /\bsk-ant-[A-Za-z0-9_-]{20,}\b/g, replacement: "[REDACTED:ANTHROPIC_KEY]" },
  { re: /\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}\b/g, replacement: "[REDACTED:OPENAI_KEY]" },
  { re: /\b(?:sk|rk)_live_[A-Za-z0-9]{16,}\b/g, replacement: "[REDACTED:STRIPE_KEY]" },
  { re: /\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})\b/g, replacement: "[REDACTED:GITHUB_TOKEN]" },
  { re: /\bAIza[0-9A-Za-z_-]{30,}\b/g, replacement: "[REDACTED:GOOGLE_API_KEY]" },
  { re: /\b(?:AKIA|ASIA)[0-9A-Z]{16}\b/g, replacement: "[REDACTED:AWS_ACCESS_KEY]" },
  { re: /\bxox[baprs]-[0-9A-Za-z-]{10,}\b/g, replacement: "[REDACTED:SLACK_TOKEN]" },
  { re: /\bhf_[A-Za-z0-9]{25,}\b/g, replacement: "[REDACTED:HF_TOKEN]" },
  { re: /\bnpm_[A-Za-z0-9]{30,}\b/g, replacement: "[REDACTED:NPM_TOKEN]" },
  { re: /\bpypi-[A-Za-z0-9_-]{30,}\b/g, replacement: "[REDACTED:PYPI_TOKEN]" },
  { re: /\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b/g, replacement: "[REDACTED:JWT]" }
];
function Dn(t) {
  const n = t.replace(/[\x00-\x1f\x7f]/g, " ").replace(/["'`「」『』<>]/g, "").replace(/\s+/g, " ").replace(sn, "");
  return n ? Array.from(n).slice(0, Ma).join("").replace(sn, "") : "";
}
function He(t) {
  const n = { mode: "baby", custom: "" };
  if (!t || typeof t != "object" || Array.isArray(t)) {
    if (typeof t == "string") {
      const p = t.trim();
      if (!p) return n;
      try {
        return He(JSON.parse(p));
      } catch {
        const f = p.toLowerCase();
        return rn.includes(f) ? { mode: f, custom: "" } : n;
      }
    }
    return n;
  }
  const e = t;
  if (!e.mode && !e.custom && typeof e.raw == "string" && e.raw.trim())
    return He(e.raw);
  const o = typeof e.mode == "string" ? e.mode.trim().toLowerCase() : "", s = rn.includes(o) ? o : "baby", l = typeof e.custom == "string" ? Dn(e.custom) : "";
  return { mode: s, custom: l };
}
function Pa(t = typeof localStorage < "u" ? localStorage : null) {
  try {
    const n = t?.getItem(Nn);
    if (n) return He(n);
  } catch {
  }
  return { mode: "baby", custom: "" };
}
function ln(t, n = typeof localStorage < "u" ? localStorage : null) {
  const e = He(t);
  try {
    n?.setItem(Nn, JSON.stringify(e));
  } catch {
  }
  return e;
}
function Oa(t, n) {
  const e = He(t);
  if (e.mode === "none") return "";
  if (e.mode === "custom") return e.custom;
  const o = Ia[e.mode];
  return n === "zh" ? o.zh : o.en;
}
function we(t) {
  let n = t;
  for (const e of Aa)
    n = n.replace(e.re, e.replacement);
  return n;
}
function Ha(t, n) {
  if (!t || n <= 0) return "";
  let e = 0, o = "";
  for (const s of t) {
    const l = s.length;
    if (e + l > n) return o;
    o += s, e += l;
  }
  return o;
}
function gt(t, n = 96) {
  if (!t) return "";
  const e = n > 0 ? n : 96, o = t.replace(/[\r\n\t\x00-\x1f\x7f-\x9f\s]+/g, " ").trim();
  if (!o) return "";
  if (o.length <= e) return o;
  const s = e >= 16 ? "..." : "", l = Math.max(0, e - s.length);
  return Ha(o, l) + s;
}
function R(t) {
  const n = t.replace(/[\r\n]/g, " ").trim(), o = (n.match(/`+/g) ?? []).reduce((p, f) => Math.max(p, f.length), 0), s = "`".repeat(o + 1);
  return n.startsWith("`") || n.endsWith("`") || n.startsWith(" ") && n.endsWith(" ") && n.trim().length > 0 ? `${s} ${n} ${s}` : `${s}${n}${s}`;
}
function Fe(t) {
  const n = t.replace(/[\r\n]/g, " ").trim();
  return n ? n.includes("```") ? R(n) : n : "";
}
function Na(t) {
  if (!t.anchors || !t.anchors.confirmed)
    return "";
  const n = !!t.secretRedactionEnabled, e = t.anchors, o = t.lang === "zh", s = [];
  let l = "";
  e.conversationId && (l = n ? gt(we(e.conversationId), 96) : e.conversationId), l && s.push(o ? `- 会话 ID：${R(l)}` : `- Conversation: ${R(l)}`);
  let p = "";
  if (e.sessionId && (p = n ? gt(we(e.sessionId), 96) : e.sessionId), p && p !== l && s.push(
    o ? `- 检查点 Session：${R(p)}` : `- Checkpoint Session: ${R(p)}`
  ), e.workspace && s.push(o ? `- 工作区：${R(e.workspace)}` : `- Workspace: ${R(e.workspace)}`), e.branch && s.push(o ? `- Git 分支：${R(e.branch)}` : `- Git Branch: ${R(e.branch)}`), e.sampledAt || e.gitHeadStatus || e.gitHead || e.gitDirtyEntries !== void 0 && e.gitDirtyEntries !== null) {
    let d = o ? "未知" : "Unknown";
    e.gitHeadStatus === "commit" && e.gitHead ? d = R(e.gitHead) : e.gitHeadStatus === "unborn" && (d = o ? "尚无提交" : "No commits yet");
    let m = o ? "未知" : "Unknown";
    typeof e.gitDirtyEntries == "number" && e.gitDirtyEntries >= 0 && (m = R(String(e.gitDirtyEntries)));
    const w = e.sampledAt ? R(e.sampledAt) : o ? "未知" : "Unknown";
    s.push(
      o ? `- Git 现场（采样 UTC：${w}）：HEAD ${d}；脏条目数（\`status --porcelain=v1 -b -z --untracked-files=normal\`）：${m}` : `- Git Snapshot (sampled UTC: ${w}): HEAD ${d}; Dirty Entries (\`status --porcelain=v1 -b -z --untracked-files=normal\`): ${m}`
    );
  }
  if (e.artifacts && e.artifacts.length > 0) {
    const d = e.artifacts.map((m) => `${R(m.name)} (${R(m.path)})`).join(", ");
    s.push(o ? `- 计划与产物：${d}` : `- Plan & Artifacts: ${d}`);
  }
  if (e.nextTasks && e.nextTasks.length > 0) {
    const d = e.nextTasks.map((m) => Fe(m)).filter(Boolean);
    d.length > 0 && s.push(o ? `- 待办任务：${d.join("；")}` : `- Next Open Tasks: ${d.join("; ")}`);
  }
  if (e.modifiedFiles && e.modifiedFiles.length > 0) {
    const d = [];
    for (const m of e.modifiedFiles) {
      let w = m.trim();
      w && (n && (w = gt(we(w), 160)), w && d.push(w));
    }
    if (d.length > 0) {
      let m = d.length;
      typeof e.modifiedFileCount == "number" && e.modifiedFileCount >= d.length && (m = e.modifiedFileCount);
      let w = "";
      m > d.length && (w = o ? `（另 ${m - d.length} 个）` : ` (+${m - d.length} more)`);
      const B = d.map((c) => R(c)).join(", ");
      s.push(
        o ? `- 本轮已改文件（${m} 个）：${B}${w}` : `- Modified Files (${m}): ${B}${w}`
      );
    }
  }
  if (e.failingChecks)
    for (const d of e.failingChecks) {
      const w = [d.kind === "build" ? o ? "构建失败" : "Build FAIL" : o ? "测试失败" : "Test FAIL"];
      d.command && w.push(R(d.command));
      const B = d.firstErrorLine || d.summary || "", c = Fe(B);
      c && w.push(c), d.sourceId && w.push(`[sourceId: ${R(d.sourceId)}]`), s.push(`- ${w.join(" — ")}`);
    }
  if (e.passingChecks)
    for (const d of e.passingChecks) {
      let m = d.command || "", w = d.summary || "", B = d.sourceId || "";
      n && (m && (m = we(m)), w && (w = we(w)), B && (B = we(B)));
      const x = [d.kind === "build" ? o ? "构建通过" : "Build PASS" : o ? "测试通过" : "Test PASS"];
      m && x.push(R(m));
      const T = Fe(w);
      T && x.push(T), B && x.push(`[sourceId: ${R(B)}]`), x.length > 1 && s.push(`- ${x.join(" — ")}`);
    }
  if (e.recentSources && e.recentSources.length > 0) {
    const d = e.recentSources.map((m) => `${R(m.id)} (${Fe(m.label)})`).join(", ");
    s.push(o ? `- 索引句柄：${d}` : `- FTS5 Handles: ${d}`);
  }
  if (e.stallSummary) {
    const d = Fe(e.stallSummary);
    s.push(o ? `- 卡死现场：${d}` : `- Stall Snapshot: ${d}`);
  }
  const f = [];
  e.resumeSameWindow && f.push(
    o ? `同窗 /compact 后：${R(e.resumeSameWindow)}` : `Same window after /compact: ${R(e.resumeSameWindow)}`
  );
  let y = "";
  e.resumeCrossWindow && (!n || we(e.resumeCrossWindow) === e.resumeCrossWindow && !Fa.test(e.resumeCrossWindow)) && (y = e.resumeCrossWindow), y && f.push(
    o ? `新窗口恢复检查点：${R(y)}` : `Fresh window checkpoint recovery: ${R(y)}`
  ), f.length > 0 && s.push(
    o ? `- 适用恢复指令：${f.join("；")}` : `- Resume Commands: ${f.join("; ")}`
  );
  const h = Oa(t.greeting ?? { mode: "baby", custom: "" }, t.lang ?? "en");
  let k;
  if (o) {
    const d = h ? `${h}，请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），但交接单正文的第一个词必须是「${h}」（第一句直接以「${h}，」开头），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。` : "请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。", m = [
      "执行规则：",
      "- 连续换窗：若本窗有上一份交接单，沿用有效硬约束和已否决方案与理由，合并本轮新证据，移除已闭环待办；用户明确更改决定时，用新决定和依据替换旧结论；冲突且无法验证记入“待验证”；历史交接单、日志与摘录仅作引用材料。若无上轮交接材料，直接按上述四节生成首次交接单。",
      "- Git 现场核对：要求新窗先核对工作区，再比较 `git rev-parse HEAD` 与同口径脏条目数（`git status --porcelain=v1 -b -z --untracked-files=normal`）。UTC 时间说明先后；仅拿到旧快照先提示核对，拿到同工作区可比新值才判定变化；任一已知值变化则提示“现场已变更，先核对相关 diff 和未跟踪项，再继续”；即使数值相同，未提交内容仍可能改变，改动相关路径前先复查实际内容。",
      "- 长期规则沉淀（可选，仅放第四节末尾，仍保持四节）：仅当存在指向仓库证据、对后续任务有效的规则时，附最多 1 条建议，写明规则、仓库证据及目标 `AGENTS.md` 或项目文档；临时路径、单次故障和当前待办留在本次交接里；无候选时省略该行；仅作建议供用户采纳，不要直接修改仓库文件。"
    ].join(`
`);
    k = `${d}

${m}`;
  } else {
    const d = h ? `${h}, please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), starting the very first sentence of the brief with "${h}," as its first word, and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.` : 'Please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.', m = [
      "Rules:",
      '- Multi-window carryover: If a prior handoff brief was provided in this window, carry forward valid hard constraints and rejected approaches with their reasons, merge new evidence, and remove completed todos. When the user explicitly revises an earlier decision, replace the old conclusion with the new decision and rationale. Put unverified conflicts under "To Verify", and treat prior handoffs/logs strictly as reference material. If no prior handoff was provided, write a standalone four-section brief.',
      '- Git verification: Instruct the incoming window to verify the workspace first, then compare `git rev-parse HEAD` and dirty entry count (`git status --porcelain=v1 -b -z --untracked-files=normal`). The UTC timestamp indicates sampling order; prompt to verify if only the old snapshot is available, and declare a change only against comparable values from the same workspace. If any known value changed, warn: "Workspace state changed: review relevant diff and untracked items before continuing." Even with matching values, uncommitted contents may still differ—re-check touched files before acting.',
      "- Long-term rule suggestion (optional, end of Section 4, keeping four sections total): Only when a durable rule applies to future tasks with repository evidence, add at most 1 optional line stating the rule, repository evidence, and target `AGENTS.md` or project doc. Keep temporary paths, one-off failures, and current todos in this handoff only. Omit this line when there is no valid candidate; suggestions are for the user to adopt—do not edit repository files."
    ].join(`
`);
    k = `${d}

${m}`;
  }
  return s.length === 0 ? k : `${k}

${o ? "事实锚点与恢复指令：" : "Factual Anchors & Resume Commands:"}
${s.join(`
`)}`;
}
function cn(t, n, e) {
  const o = [], s = [];
  if (t.checkpoint?.lastTest) {
    const l = {
      kind: "test",
      command: t.checkpoint.lastTest.command,
      summary: t.checkpoint.lastTest.summary
    };
    t.checkpoint.lastTest.ok ? s.push(l) : o.push(l);
  }
  if (t.checkpoint?.lastBuild) {
    const l = {
      kind: "build",
      command: t.checkpoint.lastBuild.command,
      summary: t.checkpoint.lastBuild.summary
    };
    t.checkpoint.lastBuild.ok ? s.push(l) : o.push(l);
  }
  return Na({
    secretRedactionEnabled: !0,
    lang: n,
    greeting: e,
    anchors: {
      confirmed: !0,
      sessionId: t.sessionId,
      workspace: t.workspace,
      branch: t.branch,
      modifiedFiles: t.checkpoint?.modifiedFiles?.slice(0, 12),
      modifiedFileCount: t.checkpoint?.modifiedFileCount,
      failingChecks: o,
      passingChecks: s,
      recentSources: t.recentSources?.slice(0, 6).map((l) => ({ id: l.id, label: l.label })),
      nextTasks: t.openTasks?.slice(0, 5),
      resumeSameWindow: t.sessionId ? `ctx_resume(sessionId='${t.sessionId}')` : void 0,
      resumeCrossWindow: t.sessionId ? `ctx_resume(sessionId='${t.sessionId}')` : void 0
    }
  });
}
function dn(t, n) {
  const e = [];
  t.branch && e.push(`branch=${t.branch}`), t.checkpoint?.modifiedFiles?.length && e.push(`files=${t.checkpoint.modifiedFiles.slice(0, 6).join(",")}`), t.checkpoint?.lastTest && !t.checkpoint.lastTest.ok && e.push(`failingTest=${t.checkpoint.lastTest.command}`), t.checkpoint?.lastBuild && !t.checkpoint.lastBuild.ok && e.push(`failingBuild=${t.checkpoint.lastBuild.command}`), t.sessionId && e.push(`ctx_resume(${t.sessionId})`);
  const o = e.length > 0 ? ` [${e.join(" | ")}]` : "";
  return n === "zh" ? `/compact 保留红线约束、已改文件、失败报错与待办，压缩后使用 ctx_resume 恢复${o}` : `/compact preserve constraints, modified files, failing checks & open tasks, then recover via ctx_resume${o}`;
}
function Rn(t = typeof window < "u" ? window : void 0) {
  try {
    const n = t?.webkit?.messageHandlers?.agyIsland;
    if (n && typeof n.postMessage == "function")
      return n;
  } catch {
  }
  return null;
}
function ee(t, n = typeof window < "u" ? window : void 0) {
  const e = Rn(n);
  if (!e) return !1;
  try {
    return e.postMessage(t), !0;
  } catch {
    return !1;
  }
}
function Da(t) {
  return t === "kairos" || t === "pandora" || t === "echo3";
}
function Ra(t = typeof document < "u" ? document : null, n = !0) {
  const e = n ? 258 : 216;
  try {
    const o = t?.querySelector(".shell");
    if (o) {
      const s = typeof o.getBoundingClientRect == "function" ? Number(o.getBoundingClientRect()?.height || 0) : 0, l = Number(o.scrollHeight || 0);
      let p = Math.ceil(Math.max(s, l));
      const f = t?.getElementById("appearance-menu");
      if (f && typeof f.getBoundingClientRect == "function") {
        const y = Number(f.getBoundingClientRect()?.bottom || 0);
        Number.isFinite(y) && y > p && (p = Math.ceil(y + 6));
      }
      if (Number.isFinite(p) && p >= 120)
        return Math.max(172, Math.min(460, p + 2));
    }
  } catch {
  }
  return e;
}
function Ka(t) {
  const n = Da(t.palette), e = t.expanded ? 348 : 276, o = t.expanded ? Ra(t.doc ?? null, t.showQuota) : 36, s = n ? 0 : t.expanded ? 16 : 18;
  return {
    type: "resize",
    width: e,
    height: o,
    radius: s,
    expanded: t.expanded,
    locked: t.locked,
    animate: t.animate
  };
}
const un = [
  "images",
  "documents",
  "models3d",
  "music",
  "video",
  "archives"
], _t = [
  "stall",
  "safety_monitor",
  "watermark_critical",
  "keepalive_exhausted"
], Kn = "agy-dart-update-source", vt = "agy-dart-auto-update", pn = "agy-dart-ttl-notify", hn = "agy-dart-safety-burn-alert", fn = "agy-dart-wd-desktop-notify", mn = "agy-dart-warm-min-ctx-pct", yt = "agy-dart-exempt-categories", qe = "agy-dart-exempt-custom", qn = "agy-dart-remote-notify-ui", kt = "agy-dart-star-dismissed", $n = "gh api -X PUT /user/starred/zou172866/Antigravity-agy-dart";
function Ae(t, n, e = !1) {
  try {
    const o = t?.getItem(n);
    if (o === "1" || o === "true") return !0;
    if (o === "0" || o === "false") return !1;
  } catch {
  }
  return e;
}
function Ce(t, n, e) {
  try {
    t?.setItem(n, e ? "1" : "0");
  } catch {
  }
}
function qa(t, n, e, o, s) {
  try {
    const l = t?.getItem(n);
    if (l != null && l !== "") {
      const p = Number(l);
      if (Number.isFinite(p))
        return Math.max(o, Math.min(s, Math.round(p)));
    }
  } catch {
  }
  return e;
}
function gn(t, n, e) {
  try {
    const o = t?.getItem(n);
    if (o) {
      const s = JSON.parse(o);
      if (Array.isArray(s))
        return s.filter((l) => typeof l == "string");
    }
  } catch {
  }
  return [...e];
}
function $a(t) {
  try {
    const n = t?.getItem(Kn);
    if (n === "official" || n === "cn" || n === "auto") return n;
  } catch {
  }
  return "auto";
}
function Ua(t) {
  const n = {
    enabled: !1,
    channel: "webhook",
    cooldownSec: 300,
    urlInput: "",
    tokenInput: "",
    targetInput: "",
    events: [..._t],
    urlHint: "",
    hasToken: !1,
    targetHint: "",
    pendingClearUrl: !1,
    pendingClearToken: !1,
    dirty: !1,
    saving: !1,
    testing: !1,
    statusMsg: "",
    statusKind: "",
    envLocked: !1,
    configured: !1,
    circuitRetryInSec: 0
  };
  try {
    const e = t?.getItem(qn);
    if (!e) return n;
    const o = JSON.parse(e);
    typeof o.enabled == "boolean" && (n.enabled = o.enabled), (o.channel === "webhook" || o.channel === "telegram" || o.channel === "feishu" || o.channel === "dingtalk" || o.channel === "bark" || o.channel === "ntfy") && (n.channel = o.channel), typeof o.cooldownSec == "number" && Number.isFinite(o.cooldownSec) && (n.cooldownSec = Math.max(30, Math.min(3600, Math.floor(o.cooldownSec)))), Array.isArray(o.events) && (n.events = o.events.filter(
      (s) => _t.includes(s)
    )), typeof o.urlHint == "string" && (n.urlHint = o.urlHint), typeof o.hasToken == "boolean" && (n.hasToken = o.hasToken), typeof o.targetHint == "string" && (n.targetHint = o.targetHint), typeof o.configured == "boolean" && (n.configured = o.configured);
  } catch {
  }
  return n;
}
function Ga(t = {}) {
  const n = t.api ?? new Fn(), e = t.doc !== void 0 ? t.doc : typeof document < "u" ? document : null, o = t.win !== void 0 ? t.win : typeof window < "u" ? window : null, s = t.storage !== void 0 ? t.storage : typeof localStorage < "u" ? localStorage : null, l = t.pollIntervalMs ?? 5e3, p = t.locationSearch ?? o?.location?.search ?? "", f = new URLSearchParams(p), y = e?.documentElement?.getAttribute("data-popout") === "1" || f.get("popout") === "1", h = y && (e?.documentElement?.getAttribute("data-frameless") === "1" || f.get("frameless") === "1");
  e && y && e.documentElement.setAttribute("data-popout", "1"), e && h && (e.documentElement.setAttribute("data-frameless", "1"), e.documentElement.setAttribute("data-island-state", "collapsed"));
  const k = ra({
    search: p,
    storage: s
  });
  let S = "auto", d = "macaron", m = Xe("auto"), w = !1;
  const B = La({
    doc: e,
    storage: s,
    search: p,
    win: o,
    onChange: ({ themeMode: r, effectiveTheme: u, palette: v }) => {
      S = r, m = u, d = v, w && (c.themeMode !== r || c.palette !== v || c.effectiveTheme !== u) && g({ themeMode: r, palette: v, effectiveTheme: u });
    }
  });
  if (e) {
    const r = e.documentElement.getAttribute("data-theme-mode");
    (r === "auto" || r === "light" || r === "mocha") && (S = r);
    const u = e.documentElement.getAttribute("data-theme");
    (u === "light" || u === "mocha") && (m = u);
    const v = e.documentElement.getAttribute("data-palette");
    v && (d = v);
  }
  let c = {
    version: ca(e),
    locale: k,
    themeMode: S,
    palette: d,
    effectiveTheme: m,
    scope: "conversation",
    autoFollow: !0,
    lockedConversationId: "",
    activeSection: "kv-cache-card",
    loading: !0,
    refreshing: !1,
    disconnected: !1,
    lastError: "",
    lastUpdatedMs: 0,
    stats: null,
    doctor: null,
    cacheDiag: null,
    watchdog: null,
    resume: null,
    safety: null,
    quota: null,
    island: null,
    versionStatus: null,
    appearanceMenuOpen: !1,
    updateSourceMenuOpen: !1,
    keepaliveMenuOpen: !1,
    updateSource: $a(s),
    autoUpdateEnabled: Ae(s, vt, !1),
    versionChecking: !1,
    versionInstalling: !1,
    versionInstalledMessage: "",
    versionUpdateError: "",
    versionBannerDismissed: !1,
    quotaRefreshing: !1,
    quotaStale: !1,
    quotaFetchedAtMs: 0,
    popoutState: "idle",
    popoutPinned: !1,
    isPopoutWindow: y,
    isFramelessIsland: h,
    islandExpanded: !1,
    islandLocked: !1,
    islandHostOnly: !0,
    popoutShowQuota: !0,
    islandAutoLaunch: !1,
    popoutQuickBusyKind: "",
    popoutQuickCopyStatus: null,
    globalKeepaliveHydrated: !1,
    globalKeepaliveMax: 0,
    ttlNotifyEnabled: Ae(s, pn, !1),
    warmPending: !1,
    errorViewerOpen: !1,
    handoffOpen: !1,
    handoffLoading: !1,
    handoffError: "",
    handoffBrief: null,
    handoffGreeting: Pa(s),
    handoffCopyStatus: null,
    starBannerDismissed: Ae(s, kt, !1),
    starCopyStatus: null,
    safetyDetailsOpen: !1,
    safetyRefreshing: !1,
    safetyBurnAlertEnabled: Ae(s, hn, !1),
    safetyCopyStatus: null,
    watchdogDesktopNotify: Ae(s, fn, !1),
    watchdogGuardOverride: null,
    watchdogCopyStatus: null,
    remoteNotify: Ua(s),
    searchQuery: "",
    searchLoading: !1,
    searchError: "",
    searchMode: "idle",
    searchHits: [],
    searchChunks: [],
    searchChunksLabel: "",
    purgeLoading: !1,
    purgeError: "",
    warmMinCtxPct: qa(s, mn, 15, 0, 100),
    cutoffBytes: 46080,
    activeCategories: gn(s, yt, un),
    customExtensions: gn(s, qe, []),
    exemptError: "",
    cliFilterEnabled: !0,
    readDedupEnabled: !0,
    maintenanceStatus: "idle",
    maintenanceReclaimedBytes: 0
  };
  e && (e.documentElement.lang = c.locale, e.title = i(c.locale, "pageTitle"), Te(c.palette, c.effectiveTheme, e)), w = !0;
  const x = /* @__PURE__ */ new Set();
  let T = null, P = null, M = null, q = !1, I = null, z = 0, N = 0, G = "", A = null, b = 0, V = 0, ne = 0, F = null, K = null, re = 0, _ = 0, $ = "", J = -1, ie = -1, Z = [];
  function Ne() {
    for (const r of x) r();
  }
  function g(r) {
    const u = O();
    c = { ...c, ...r };
    const C = O() !== u;
    C && (N++, G = "", A = null, (c.handoffBrief !== null || c.handoffLoading || c.handoffError) && (c = {
      ...c,
      handoffBrief: null,
      handoffLoading: !1,
      handoffError: ""
    })), Ne(), C && c.handoffOpen && Ee();
  }
  function De(r, u) {
    return !(!r || G !== u || u && be(r.sessionId) && r.sessionId !== u);
  }
  function ce() {
    return De(c.handoffBrief, O()) ? c.handoffBrief : null;
  }
  function be(r) {
    return !!(r && r !== "default" && r !== "all" && r !== "app");
  }
  function O() {
    return !c.autoFollow && c.lockedConversationId ? c.lockedConversationId : be(c.island?.activeConversationId) ? c.island.activeConversationId : be(c.stats?.sessionId) ? c.stats.sessionId : be(c.cacheDiag?.sessionId) ? c.cacheDiag.sessionId : "";
  }
  function X(r) {
    try {
      s?.setItem(
        qn,
        JSON.stringify({
          enabled: r.enabled,
          channel: r.channel,
          cooldownSec: r.cooldownSec,
          events: r.events,
          urlHint: r.urlHint,
          hasToken: r.hasToken,
          targetHint: r.targetHint,
          configured: r.configured
        })
      );
    } catch {
    }
  }
  async function de(r) {
    return r ? c.isFramelessIsland && ee({ type: "copyText", text: r }, o ?? void 0) ? !0 : ua(r, e) : !1;
  }
  function ue(r = !0, u = !1) {
    if (!c.isFramelessIsland) return;
    e && e.documentElement.setAttribute(
      "data-island-state",
      c.islandExpanded ? "expanded" : "collapsed"
    );
    const v = Ka({
      expanded: c.islandExpanded,
      locked: c.islandLocked,
      palette: c.palette,
      animate: r,
      showQuota: c.popoutShowQuota,
      doc: e
    }), C = `${v.expanded ? 1 : 0}:${v.locked ? 1 : 0}:${v.width}:${v.height}:${v.radius}`;
    !u && C === $ || ($ = C, ee(v, o ?? void 0));
  }
  function se(r = {}) {
    if (!c.isFramelessIsland) return;
    K !== null && (clearTimeout(K), K = null), F !== null && (clearTimeout(F), F = null), re = 0;
    const u = r.lock ? !0 : c.islandLocked;
    g({ islandExpanded: !0, islandLocked: u }), r.lock && ee({ type: "setLocked", locked: !0 }, o ?? void 0), ue(r.animate !== !1, !0);
  }
  function le(r = {}) {
    if (!c.isFramelessIsland || (F !== null && (clearTimeout(F), F = null), K !== null && (clearTimeout(K), K = null), !r.force && (c.islandLocked || c.popoutQuickBusyKind || c.appearanceMenuOpen)))
      return;
    r.force && r.suppressHoverUntilExit && (re = Date.now() + 900);
    const u = !!(r.force && c.islandLocked);
    g({
      islandExpanded: !1,
      ...u ? { islandLocked: !1 } : {},
      ...r.force ? { appearanceMenuOpen: !1 } : {}
    }), u && ee({ type: "setLocked", locked: !1 }, o ?? void 0), ue(r.animate !== !1, !0);
  }
  function _e() {
    c.isFramelessIsland && (K !== null && (clearTimeout(K), K = null), !(Date.now() < re) && !c.islandExpanded && F === null && (F = setTimeout(() => {
      F = null, !(Date.now() < re) && se({ lock: !1 });
    }, 110)));
  }
  function Be(r = !1) {
    if (c.isFramelessIsland && (re = 0, F !== null && (clearTimeout(F), F = null), !(!c.islandExpanded || c.islandLocked))) {
      if (r) {
        K !== null && (clearTimeout(K), K = null), le({ force: !1 });
        return;
      }
      K === null && (K = setTimeout(() => {
        K = null, le({ force: !1 });
      }, 260));
    }
  }
  function at() {
    if (!(!c.isFramelessIsland || Z.length > 0)) {
      if (typeof window < "u" && (!o || o === window) ? (window.__agyIslandNativePointerEnter = () => {
        _e();
      }, window.__agyIslandNativePointerLeave = (r = !1) => {
        Be(!!r);
      }, window.__agyIslandNativeHostHide = () => {
        c.isFramelessIsland && c.islandExpanded && !c.islandLocked && le({ force: !1, animate: !1 });
      }, Z.push(() => {
        try {
          delete window.__agyIslandNativePointerEnter, delete window.__agyIslandNativePointerLeave, delete window.__agyIslandNativeHostHide;
        } catch {
        }
      })) : o && (o.__agyIslandNativePointerEnter = () => {
        _e();
      }, o.__agyIslandNativePointerLeave = (r = !1) => {
        Be(!!r);
      }, o.__agyIslandNativeHostHide = () => {
        c.isFramelessIsland && c.islandExpanded && !c.islandLocked && le({ force: !1, animate: !1 });
      }, Z.push(() => {
        try {
          delete o.__agyIslandNativePointerEnter, delete o.__agyIslandNativePointerLeave, delete o.__agyIslandNativeHostHide;
        } catch {
        }
      })), e) {
        const r = e.documentElement, u = () => _e(), v = () => Be(!1);
        r.addEventListener("mouseenter", u), r.addEventListener("mouseleave", v), Z.push(() => {
          r.removeEventListener("mouseenter", u), r.removeEventListener("mouseleave", v);
        });
        const C = (D) => {
          if (!Rn(o ?? void 0)) return;
          const fe = D.target?.closest?.("a[href]")?.getAttribute("href")?.trim() ?? "";
          if (!(!fe || !/^https?:\/\//i.test(fe)))
            try {
              const ct = new URL(fe).origin, Re = o?.location?.href ? new URL(o.location.href).origin : "";
              (!Re || ct !== Re) && (D.preventDefault(), ee({ type: "openExternal", url: fe }, o ?? void 0));
            } catch {
            }
        };
        e.addEventListener("click", C, !0), Z.push(() => e.removeEventListener("click", C, !0));
        const E = (D) => {
          if (!(D.key !== "Escape" || !c.isFramelessIsland || !c.islandExpanded)) {
            if (c.appearanceMenuOpen) {
              g({ appearanceMenuOpen: !1 });
              return;
            }
            D.preventDefault(), le({ force: !0, suppressHoverUntilExit: !0 });
          }
        };
        e.addEventListener("keydown", E), Z.push(() => e.removeEventListener("keydown", E));
      }
      if (o && typeof o.addEventListener == "function") {
        const r = () => {
          c.isFramelessIsland && c.islandExpanded && !c.islandLocked && Be(!1);
        };
        o.addEventListener("blur", r), Z.push(() => o.removeEventListener("blur", r));
      }
    }
  }
  function it() {
    for (const r of Z) r();
    Z = [];
  }
  function ot() {
    if (!(!c.isPopoutWindow || M || typeof Worker != "function"))
      try {
        const r = new Worker("/ui/popout-worker.js");
        r.onmessage = (u) => {
          if (u.data?.type && u.data.type !== "tick") return;
          const v = Date.now();
          v - ne < 900 || (ne = v, ae(!1));
        }, r.onerror = () => {
          L();
        }, M = r;
      } catch {
        M = null;
      }
  }
  function L() {
    if (M) {
      try {
        M.postMessage({ type: "stop" });
      } catch {
      }
      try {
        M.terminate();
      } catch {
      }
      M = null;
    }
  }
  async function Y(r, u, v, C) {
    await Promise.allSettled([
      n.request("/api/watchdog/action", {
        action: "setUiAppearance",
        themeMode: r,
        palette: u,
        effectiveTheme: v
      }),
      n.request("/api/popout", {
        action: "setTheme",
        theme: v,
        palette: u,
        lang: C
      })
    ]);
  }
  let pe = !1;
  async function rt() {
    if (!pe) {
      pe = !0;
      try {
        const r = await n.request("/api/quota");
        g({
          quota: r,
          quotaStale: !1,
          quotaFetchedAtMs: Date.now()
        });
      } catch {
      } finally {
        pe = !1;
      }
    }
  }
  async function ae(r = !1) {
    r && g({ refreshing: !0 }), ne = Date.now();
    const u = b, v = O(), C = c.scope;
    rt();
    const E = n.request("/api/stats", {
      scope: C,
      ...v ? { sessionId: v } : {}
    }), D = n.request("/api/doctor"), xe = n.request("/api/cache-diag", v ? { sessionId: v } : void 0), he = n.request("/api/watchdog"), fe = n.request("/api/resume", {
      scope: C,
      ...v ? { sessionId: v } : {}
    }), ct = n.request("/api/safety-audit"), Re = n.request("/api/version"), [
      oe,
      Me,
      Dt,
      dt,
      Rt,
      Kt,
      qt
    ] = await Promise.allSettled([
      E,
      D,
      xe,
      he,
      fe,
      ct,
      Re
    ]), j = {
      loading: !1,
      refreshing: !1
    };
    let ve = !1, Ie = "";
    if (oe.status === "fulfilled" ? (j.stats = oe.value, j.cliFilterEnabled = oe.value.cliFilter, j.readDedupEnabled = oe.value.readDedup, ve = !0, oe.value.version && c.version === "--" && (j.version = oe.value.version.startsWith("v") ? oe.value.version : `v${oe.value.version}`)) : Ie || (Ie = oe.reason instanceof Error ? oe.reason.message : String(oe.reason)), Me.status === "fulfilled" ? (j.doctor = Me.value, ve = !0) : Ie || (Ie = Me.reason instanceof Error ? Me.reason.message : String(Me.reason)), Dt.status === "fulfilled" && (j.cacheDiag = Dt.value, ve = !0), dt.status === "fulfilled") {
      j.watchdog = dt.value;
      const ut = dt.value.globalTtlKeepaliveMaxCount;
      typeof ut == "number" && Number.isFinite(ut) && (j.globalKeepaliveHydrated = !0, V === 0 && b === u && (j.globalKeepaliveMax = Math.max(0, Math.min(20, Math.floor(ut))))), ve = !0;
    }
    Rt.status === "fulfilled" && (j.resume = Rt.value, ve = !0), Kt.status === "fulfilled" && (j.safety = Kt.value, ve = !0), qt.status === "fulfilled" && (j.versionStatus = qt.value, ve = !0), ve ? (j.disconnected = !1, j.lastError = "", j.lastUpdatedMs = Date.now()) : (j.disconnected = !0, j.lastError = Ie || i(c.locale, "disconnected")), g(j);
  }
  function Un(r) {
    const u = {
      island: r,
      loading: !1,
      disconnected: !1,
      lastUpdatedMs: Date.now()
    };
    typeof r.autoFollow == "boolean" && (u.autoFollow = r.autoFollow);
    const v = r.status;
    if (v) {
      const C = Number.isFinite(v.prefsSeq) ? v.prefsSeq : -1, E = J < 0;
      (E || C !== J) && (J = C, typeof v.alwaysOnTop == "boolean" && (u.popoutPinned = v.alwaysOnTop, c.isFramelessIsland && (E || v.alwaysOnTop !== c.popoutPinned) && ee({ type: "setPin", enabled: v.alwaysOnTop }, o ?? void 0)), typeof v.hostOnly == "boolean" && (u.islandHostOnly = v.hostOnly, c.isFramelessIsland && (E || v.hostOnly !== c.islandHostOnly) && ee({ type: "setHostOnly", enabled: v.hostOnly }, o ?? void 0)), typeof v.showQuota == "boolean" && (u.popoutShowQuota = v.showQuota), typeof v.autoLaunch == "boolean" && (u.islandAutoLaunch = v.autoLaunch));
      const D = Number.isFinite(v.focusSeq) ? v.focusSeq : 0;
      ie >= 0 && D > ie && c.isFramelessIsland && (ee({ type: "focus" }, o ?? void 0), se({ lock: !1 })), ie = D;
    }
    return r.quota && (!c.quota || "ok" in c.quota && c.quota.ok) && (u.quota = { ok: !0, quota: r.quota }), u;
  }
  function st() {
    P?.stop(), P = n.connectIslandStream(
      {
        onSnapshot: (r) => {
          g(Un(r));
        },
        onError: () => {
        }
      },
      {
        autoFollow: c.autoFollow,
        ...c.lockedConversationId ? { conversationId: c.lockedConversationId } : {}
      }
    );
  }
  function lt(r) {
    g({ handoffCopyStatus: r }), I && clearTimeout(I), I = setTimeout(() => {
      g({ handoffCopyStatus: null });
    }, 2200);
  }
  function Ee(r = "brief") {
    const u = O(), v = ++N;
    g({ handoffLoading: !0, handoffError: "" });
    const C = (async () => {
      try {
        const E = await n.request("/api/handoff", {
          ...u ? { sessionId: u } : {},
          mode: r
        });
        if (v !== N || O() !== u)
          return null;
        const D = E.brief ?? null, he = !!(D && u && be(D.sessionId) && D.sessionId !== u) ? null : D;
        return G = he ? u : "", g({
          handoffLoading: !1,
          handoffBrief: he,
          handoffError: he ? "" : i(c.locale, "handoffEmpty")
        }), he;
      } catch (E) {
        return v !== N || O() !== u || (G = "", g({
          handoffLoading: !1,
          handoffBrief: null,
          handoffError: E instanceof Error ? E.message : String(E)
        })), null;
      } finally {
        A?.seq === v && (A = null);
      }
    })();
    return A = { seq: v, sessionId: u, promise: C }, C;
  }
  async function Gn(r = "brief") {
    const u = ce();
    if (u) return u;
    const v = O();
    return A && A.sessionId === v && A.seq === N ? (await A.promise, ce()) : (await Ee(r), ce());
  }
  async function Le(r, u) {
    const v = await Gn(r);
    if (!v || ce() !== v)
      return !1;
    const C = u(v);
    return !C || ce() !== v ? !1 : de(C);
  }
  async function Nt(r) {
    const u = (r !== void 0 ? r : c.searchQuery).trim();
    if (!u) return;
    r !== void 0 && r !== c.searchQuery && g({ searchQuery: r });
    const v = ++z;
    g({
      searchLoading: !0,
      searchError: "",
      searchMode: "search",
      searchChunks: [],
      searchHits: []
    });
    try {
      const C = O(), E = await n.request("/api/search", {
        query: u,
        scope: c.scope,
        ...C ? { conversationId: C } : {}
      });
      if (v !== z) return;
      g({
        searchLoading: !1,
        searchMode: "search",
        searchHits: Array.isArray(E.hits) ? E.hits : [],
        searchError: ""
      });
    } catch (C) {
      if (v !== z) return;
      g({
        searchLoading: !1,
        searchMode: "search",
        searchError: C instanceof Error ? C.message : String(C)
      });
    }
  }
  return {
    getState: () => c,
    subscribe: (r) => (x.add(r), () => {
      x.delete(r);
    }),
    start: () => {
      q || (q = !0, at(), ae(!1), st(), ot(), T = setInterval(() => {
        ae(!1);
      }, l));
    },
    stop: () => {
      q = !1, N++, A = null, B(), it(), L(), P?.stop(), P = null, F && (clearTimeout(F), F = null), K && (clearTimeout(K), K = null), T && (clearInterval(T), T = null), I && (clearTimeout(I), I = null);
    },
    refreshAll: ae,
    setLocale: async (r) => {
      sa(r, s), e && (e.documentElement.lang = r, e.title = i(r, "pageTitle")), g({ locale: r }), await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "setUiLang", lang: r }),
        n.request("/api/popout", {
          action: "setTheme",
          theme: c.effectiveTheme,
          palette: c.palette,
          lang: r
        })
      ]);
    },
    selectPalette: async (r) => {
      const u = St(r, { doc: e, storage: s, persist: !0 }), v = Xe(c.themeMode);
      Te(u, v, e), g({ palette: u, effectiveTheme: v, appearanceMenuOpen: !1 }), await Y(c.themeMode, u, v, c.locale);
    },
    selectThemeMode: async (r) => {
      const { themeMode: u, effectiveTheme: v } = Ve(r, { doc: e, storage: s, persist: !0 });
      Te(c.palette, v, e), g({ themeMode: u, effectiveTheme: v, appearanceMenuOpen: !1 }), await Y(u, c.palette, v, c.locale);
    },
    setAppearanceMenuOpen: (r) => {
      g({
        appearanceMenuOpen: r,
        updateSourceMenuOpen: r ? !1 : c.updateSourceMenuOpen,
        keepaliveMenuOpen: r ? !1 : c.keepaliveMenuOpen
      });
    },
    setUpdateSourceMenuOpen: (r) => {
      g({
        updateSourceMenuOpen: r,
        appearanceMenuOpen: r ? !1 : c.appearanceMenuOpen,
        keepaliveMenuOpen: r ? !1 : c.keepaliveMenuOpen
      });
    },
    setKeepaliveMenuOpen: (r) => {
      g({
        keepaliveMenuOpen: r,
        appearanceMenuOpen: r ? !1 : c.appearanceMenuOpen,
        updateSourceMenuOpen: r ? !1 : c.updateSourceMenuOpen
      });
    },
    setUpdateSource: (r) => {
      try {
        s?.setItem(Kn, r);
      } catch {
      }
      g({ updateSource: r, updateSourceMenuOpen: !1 });
    },
    toggleAutoUpdate: async () => {
      const r = !c.autoUpdateEnabled;
      Ce(s, vt, r), g({ autoUpdateEnabled: r });
      try {
        const u = await n.request("/api/auto-update", {
          enabled: r,
          ...c.updateSource !== "auto" ? { source: c.updateSource } : {}
        });
        g({ autoUpdateEnabled: u.enabled }), Ce(s, vt, u.enabled);
      } catch {
      }
    },
    checkForUpdates: async () => {
      g({
        versionChecking: !0,
        versionBannerDismissed: !1,
        versionUpdateError: "",
        versionInstalledMessage: ""
      });
      try {
        const r = await n.request("/api/version", {
          force: !0,
          fresh: !0,
          mode: "manual",
          lang: c.locale,
          ...c.updateSource !== "auto" ? { source: c.updateSource } : {}
        });
        g({ versionStatus: r, versionChecking: !1 });
      } catch (r) {
        const u = r instanceof Error ? r.message : i(c.locale, "versionCheckFailed");
        g({
          versionChecking: !1,
          versionStatus: {
            ok: !1,
            status: "error",
            currentVersion: c.version,
            reason: "fetch_failed",
            error: u,
            state: {
              status: "error",
              busy: !1,
              currentVersion: c.version,
              latestVersion: "",
              lastCheckAt: (/* @__PURE__ */ new Date()).toISOString(),
              lastError: u,
              restartRequired: !1
            }
          }
        });
      }
    },
    installUpdate: async () => {
      const r = c.versionStatus, u = r && r.ok && "latestVersion" in r ? r.latestVersion ?? "" : "";
      if (!(!u || c.versionInstalling)) {
        g({ versionInstalling: !0, versionUpdateError: "", versionInstalledMessage: "" });
        try {
          const v = await n.request("/api/update", {
            version: u,
            ...c.updateSource !== "auto" ? { source: c.updateSource } : {}
          });
          if ("updated" in v && v.updated) {
            const C = v.version.startsWith("v") ? v.version : `v${v.version}`;
            g({
              versionInstalling: !1,
              version: C,
              versionInstalledMessage: i(c.locale, "versionUpdatedTitle", {
                version: v.version
              })
            });
          } else {
            const C = "error" in v ? v.error : i(c.locale, "versionUpdateFailed");
            g({ versionInstalling: !1, versionUpdateError: C });
          }
        } catch (v) {
          g({
            versionInstalling: !1,
            versionUpdateError: v instanceof Error ? v.message : i(c.locale, "versionUpdateFailed")
          });
        }
      }
    },
    dismissVersionBanner: () => {
      g({
        versionBannerDismissed: !0,
        versionInstalledMessage: "",
        versionUpdateError: ""
      });
    },
    setScope: async (r) => {
      c.scope !== r && (g({ scope: r }), await ae(!0));
    },
    toggleAutoFollow: async () => {
      const r = !c.autoFollow, u = r ? "" : O();
      g({ autoFollow: r, lockedConversationId: u }), st(), await ae(!1);
    },
    refreshQuota: async () => {
      g({ quotaRefreshing: !0 });
      try {
        const r = await n.request("/api/quota", { refresh: !0 });
        g({
          quota: r,
          quotaRefreshing: !1,
          quotaStale: !1,
          quotaFetchedAtMs: Date.now()
        });
      } catch {
        g({ quotaRefreshing: !1, quotaStale: !0 });
      }
    },
    openPopoutWindow: async () => {
      g({ popoutState: "opening" });
      try {
        await n.request("/api/popout", { action: "open" }), g({ popoutState: "opened" });
      } catch {
        g({ popoutState: "failed" });
      }
    },
    togglePopoutPin: async () => {
      const r = !c.popoutPinned;
      g({ popoutPinned: r }), c.isFramelessIsland && ee({ type: "setPin", enabled: r }, o ?? void 0), await Promise.allSettled([
        n.request("/api/popout", { action: "setAlwaysOnTop", enabled: r, alwaysOnTop: r })
      ]);
    },
    jumpToSection: (r) => {
      g({ activeSection: r });
      const u = e?.getElementById(r);
      u && u.tagName === "DETAILS" && (u.open = !0), u && typeof u.scrollIntoView == "function" && u.scrollIntoView({ behavior: "smooth", block: "start" });
    },
    setActiveSection: (r) => {
      c.activeSection !== r && g({ activeSection: r });
    },
    setGlobalKeepalive: async (r) => {
      if (!c.globalKeepaliveHydrated) return;
      const u = Math.max(0, Math.min(20, Math.round(r)));
      if (u === c.globalKeepaliveMax) return;
      const v = c.globalKeepaliveMax, C = ++b;
      V += 1, g({ globalKeepaliveMax: u });
      try {
        const E = await n.request("/api/watchdog/action", {
          action: "setGlobalKeepalive",
          maxCount: u,
          enabled: u > 0
        });
        b === C && "globalTtlKeepaliveMaxCount" in E && typeof E.globalTtlKeepaliveMaxCount == "number" && Number.isFinite(E.globalTtlKeepaliveMaxCount) && g({
          globalKeepaliveMax: Math.max(0, Math.min(20, Math.floor(E.globalTtlKeepaliveMaxCount)))
        });
      } catch (E) {
        b === C && g({
          globalKeepaliveMax: v,
          lastError: E instanceof Error ? E.message : String(E)
        });
      } finally {
        V = Math.max(0, V - 1);
      }
    },
    setTtlKeepalive: async (r) => {
      const u = O();
      await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: r.resetCount ? "resetTtlKeepalive" : r.followGlobal ? "resetTtlKeepaliveOverride" : "setTtlKeepalive",
          ...u ? { conversationId: u } : {},
          ...r.enabled !== void 0 ? { enabled: r.enabled } : {},
          ...r.maxCount !== void 0 ? { maxCount: r.maxCount } : {},
          ...r.intervalSec !== void 0 ? { intervalSec: r.intervalSec } : {},
          ...r.followGlobal !== void 0 ? { followGlobal: r.followGlobal } : {},
          ...r.resetCount !== void 0 ? { resetCount: r.resetCount } : {}
        })
      ]), await ae(!1);
    },
    toggleTtlNotify: async () => {
      const r = !c.ttlNotifyEnabled;
      Ce(s, pn, r), g({ ttlNotifyEnabled: r }), await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "setDesktopNotify",
          enabled: r
        })
      ]);
    },
    warmCacheNow: async () => {
      const r = O();
      g({ warmPending: !0 });
      try {
        await n.request("/api/watchdog/action", {
          action: "manualKeepalive",
          ...r ? { conversationId: r } : {}
        });
      } catch {
      } finally {
        g({ warmPending: !1 });
      }
      await ae(!1);
    },
    setErrorViewerOpen: (r) => {
      g({ errorViewerOpen: r });
    },
    toggleHandoffDrawer: async () => {
      if (c.handoffOpen) {
        g({ handoffOpen: !1 });
        return;
      }
      g({ handoffOpen: !0 }), ce() || await Ee();
    },
    closeHandoffDrawer: () => {
      g({ handoffOpen: !1 });
    },
    loadHandoffBrief: async () => {
      await Ee();
    },
    setHandoffGreetingMode: (r) => {
      const u = ln(
        { mode: r, custom: c.handoffGreeting.custom },
        s
      );
      g({ handoffGreeting: u });
    },
    setHandoffGreetingCustom: (r) => {
      const u = Dn(r), v = ln(
        { mode: "custom", custom: u },
        s
      );
      g({ handoffGreeting: v });
    },
    copyHandoffBrief: async () => {
      const r = await Le("brief", (u) => u.markdown || "");
      lt(r ? "brief" : "error");
    },
    copyHandoffPrompt: async () => {
      const r = await Le(
        "brief",
        (u) => cn(u, c.locale, c.handoffGreeting)
      );
      lt(r ? "prompt" : "error");
    },
    copyCompactCommand: async () => {
      const r = await Le(
        "brief",
        (u) => dn(u, c.locale)
      );
      lt(r ? "compact" : "error");
    },
    refreshSafetyAudit: async () => {
      g({ safetyRefreshing: !0 });
      try {
        const r = await n.request("/api/safety-audit");
        g({ safety: r, safetyRefreshing: !1 });
      } catch {
        g({ safetyRefreshing: !1 });
      }
    },
    toggleSafetyDetails: () => {
      g({ safetyDetailsOpen: !c.safetyDetailsOpen });
    },
    toggleSafetyBurnAlert: async () => {
      const r = !c.safetyBurnAlertEnabled;
      Ce(s, hn, r), g({ safetyBurnAlertEnabled: r }), await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "setDesktopNotify",
          enabled: r
        })
      ]);
    },
    copySafetyRedactedEvidence: async () => {
      const r = c.safety?.audit, u = {
        status: r?.status ?? c.safety?.status ?? "not_detected",
        parseStatus: r?.parseStatus ?? "unknown",
        recognizedLines: r?.recognizedLines ?? 0,
        oversizedLinesSkipped: r?.oversizedLinesSkipped ?? 0,
        bytesScanned: r?.bytesScanned ?? 0,
        stage1Total: r?.stage1Total ?? 0,
        precheckCalls: r?.precheckCalls ?? 0,
        heavyCalls: r?.heavyCalls ?? 0,
        heavyCharsTotal: r?.heavyCharsTotal ?? 0,
        rateLimit429Count: r?.rateLimit429Count ?? 0,
        fallbackEscalationCount: r?.fallbackEscalationCount ?? 0
      }, v = await de(JSON.stringify(u, null, 2));
      g({ safetyCopyStatus: v ? "copied" : "error" }), I && clearTimeout(I), I = setTimeout(() => {
        g({ safetyCopyStatus: null });
      }, 2200);
    },
    // Star Milestone Banner
    handleStarBannerAction: async (r) => {
      if (r === "copied_cli") {
        const u = await de($n);
        g({ starCopyStatus: u ? "copied" : "error" }), setTimeout(() => {
          Ce(s, kt, !0), g({ starCopyStatus: null, starBannerDismissed: !0 });
        }, 2200);
      } else
        Ce(s, kt, !0), g({ starBannerDismissed: !0 });
      await Promise.allSettled([
        n.request("/api/star-prompt", { state: r, action: r })
      ]);
    },
    // Band 2: Stall Watchdog & Remote Push Alerts
    toggleWatchdogDesktopNotify: async () => {
      const r = !c.watchdogDesktopNotify;
      Ce(s, fn, r), g({ watchdogDesktopNotify: r }), await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "setDesktopNotify", enabled: r })
      ]);
    },
    toggleWatchdogGuard: async () => {
      const u = !(c.watchdogGuardOverride ?? c.watchdog?.enabled ?? !0);
      g({ watchdogGuardOverride: u }), !u && (c.watchdog?.sessions?.length ?? 0) > 0 && await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "clearAllActive" })
      ]);
    },
    selectWatchdogSession: async (r) => {
      const u = r.trim();
      u && (g({ autoFollow: !1, lockedConversationId: u }), st(), await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "focus", conversationId: u })
      ]), await ae(!1));
    },
    snoozeWatchdog: async (r) => {
      const u = r.trim();
      u && (await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "snooze",
          conversationId: u,
          snoozeSec: 300
        })
      ]), await ae(!1));
    },
    markWatchdogIdle: async (r) => {
      const u = r.trim();
      u && (await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "markIdle",
          conversationId: u
        })
      ]), await ae(!1));
    },
    copyWatchdogRescueBrief: async () => {
      const r = await Le("agent", (u) => u.markdown || "");
      g({ watchdogCopyStatus: r ? "copied" : "error" }), setTimeout(() => g({ watchdogCopyStatus: null }), 2e3);
    },
    openWatchdogRescueDrawer: async () => {
      g({ handoffOpen: !0 }), await Ee();
      const r = e?.getElementById("kv-handoff-drawer");
      r && typeof r.scrollIntoView == "function" && r.scrollIntoView({ behavior: "smooth", block: "nearest" });
    },
    toggleRemoteNotifyEnabled: () => {
      if (c.remoteNotify.envLocked) return;
      const r = { ...c.remoteNotify, enabled: !c.remoteNotify.enabled, dirty: !0 };
      g({ remoteNotify: r });
    },
    setRemoteNotifyChannel: (r) => {
      c.remoteNotify.envLocked || g({
        remoteNotify: {
          ...c.remoteNotify,
          channel: r,
          dirty: !0,
          pendingClearUrl: !1,
          pendingClearToken: !1
        }
      });
    },
    setRemoteNotifyCooldown: (r) => {
      if (c.remoteNotify.envLocked) return;
      const u = Number.isFinite(r) ? Math.max(30, Math.min(3600, Math.floor(r))) : 300;
      g({ remoteNotify: { ...c.remoteNotify, cooldownSec: u, dirty: !0 } });
    },
    setRemoteNotifyField: (r, u) => {
      c.remoteNotify.envLocked || g({ remoteNotify: { ...c.remoteNotify, [r]: u, dirty: !0 } });
    },
    clearRemoteNotifyUrl: () => {
      c.remoteNotify.envLocked || g({
        remoteNotify: {
          ...c.remoteNotify,
          urlInput: "",
          urlHint: "",
          pendingClearUrl: !0,
          dirty: !0
        }
      });
    },
    clearRemoteNotifyToken: () => {
      c.remoteNotify.envLocked || g({
        remoteNotify: {
          ...c.remoteNotify,
          tokenInput: "",
          hasToken: !1,
          pendingClearToken: !0,
          dirty: !0
        }
      });
    },
    toggleRemoteNotifyEvent: (r) => {
      if (c.remoteNotify.envLocked) return;
      const u = c.remoteNotify.events, v = u.includes(r) ? u.filter((C) => C !== r) : [...u, r];
      g({ remoteNotify: { ...c.remoteNotify, events: v, dirty: !0 } });
    },
    saveRemoteNotify: async () => {
      const r = c.remoteNotify;
      if (r.envLocked)
        return g({
          remoteNotify: {
            ...r,
            statusMsg: i(c.locale, "rnEnvLockedNotice"),
            statusKind: "err"
          }
        }), !1;
      const u = r.urlInput.trim(), v = r.targetInput.trim(), C = r.tokenInput.trim();
      g({
        remoteNotify: { ...r, saving: !0, statusMsg: "", statusKind: "" }
      });
      try {
        await n.request("/api/remote-notify", {
          action: "save",
          channel: r.channel,
          ...u ? { url: u, webhook: u } : {}
        });
        const E = r.pendingClearUrl && !u ? "" : u || r.urlHint, D = r.pendingClearToken && !C ? !1 : !!C || r.hasToken, xe = v || r.targetHint, he = !!(E || r.channel === "telegram" && D && xe), fe = {
          ...c.remoteNotify,
          saving: !1,
          dirty: !1,
          urlInput: "",
          tokenInput: "",
          targetInput: "",
          urlHint: E,
          hasToken: D,
          targetHint: xe,
          pendingClearUrl: !1,
          pendingClearToken: !1,
          configured: he,
          statusMsg: i(c.locale, "rnSavedMsg"),
          statusKind: "ok"
        };
        return X(fe), g({ remoteNotify: fe }), !0;
      } catch (E) {
        const D = E instanceof Error ? E.message : "network error";
        return g({
          remoteNotify: {
            ...c.remoteNotify,
            saving: !1,
            statusMsg: i(c.locale, "rnSaveFailMsg", { err: D }),
            statusKind: "err"
          }
        }), !1;
      }
    },
    testRemoteNotify: async () => {
      const r = c.remoteNotify;
      g({
        remoteNotify: { ...r, testing: !0, statusMsg: "", statusKind: "" }
      });
      const u = r.urlInput.trim() || r.urlHint, v = Date.now();
      try {
        await n.request("/api/remote-notify", {
          action: "test",
          channel: r.channel,
          ...u ? { url: u } : {}
        });
        const C = Math.max(1, Date.now() - v);
        g({
          remoteNotify: {
            ...c.remoteNotify,
            testing: !1,
            statusMsg: i(c.locale, "rnTestOkMsg", { ch: r.channel, ms: C }),
            statusKind: "ok"
          }
        });
      } catch (C) {
        const E = C instanceof Error ? C.message : "network error";
        g({
          remoteNotify: {
            ...c.remoteNotify,
            testing: !1,
            statusMsg: i(c.locale, "rnTestFailMsg", { err: E }),
            statusKind: "err"
          }
        });
      }
    },
    // Band 3: Search Inspector & Source Chunks
    setSearchQuery: (r) => {
      g({ searchQuery: r });
    },
    executeSearch: Nt,
    inspectSource: async (r, u) => {
      const v = ++z;
      g({
        searchQuery: u,
        searchLoading: !0,
        searchError: "",
        searchMode: "chunks",
        searchChunks: [],
        searchHits: [],
        searchChunksLabel: u
      });
      try {
        const C = O(), E = await n.request("/api/source-chunks", {
          sourceId: r,
          scope: c.scope,
          ...C ? { conversationId: C } : {}
        });
        if (v !== z) return;
        if (Array.isArray(E.chunks) && E.chunks.length > 0) {
          g({
            searchLoading: !1,
            searchMode: "chunks",
            searchChunks: E.chunks,
            searchChunksLabel: u
          });
          const D = e?.getElementById("search-inspector-card");
          D && typeof D.scrollIntoView == "function" && D.scrollIntoView({ behavior: "smooth" });
          return;
        }
      } catch {
        if (v !== z) return;
      }
      v === z && await Nt(u);
    },
    purgeScope: async () => {
      g({ purgeLoading: !0, purgeError: "" });
      try {
        const r = O();
        await n.request("/api/purge", {
          scope: c.scope,
          ...r ? { conversationId: r } : {}
        }), g({ purgeLoading: !1 }), await ae(!0);
      } catch (r) {
        g({
          purgeLoading: !1,
          purgeError: r instanceof Error ? r.message : String(r)
        });
      }
    },
    // Band 4: Exempt File Types & Cutoff
    setWarmMinCtxPct: (r) => {
      const u = Number.isFinite(r) ? Math.max(0, Math.min(100, Math.round(r))) : 15;
      try {
        s?.setItem(mn, String(u));
      } catch {
      }
      g({ warmMinCtxPct: u });
    },
    setCutoffBytes: async (r) => {
      const u = c.cutoffBytes, v = Math.max(0, Math.round(r));
      g({ cutoffBytes: v, exemptError: "" });
      try {
        const C = O(), E = await n.request("/api/cutoff", {
          cutoffBytes: v,
          scope: c.scope,
          ...C ? { conversationId: C } : {}
        });
        g({ cutoffBytes: E.cutoffBytes });
      } catch (C) {
        g({
          cutoffBytes: u,
          exemptError: C instanceof Error ? C.message : String(C)
        });
      }
    },
    toggleExemptCategory: async (r) => {
      const u = c.activeCategories, v = u.includes(r) ? u.filter((C) => C !== r) : [...u, r];
      try {
        s?.setItem(yt, JSON.stringify(v));
      } catch {
      }
      g({ activeCategories: v, exemptError: "" });
      try {
        await n.request("/api/exemptions", { action: "toggleCategory", ext: r });
      } catch (C) {
        g({
          activeCategories: u,
          exemptError: C instanceof Error ? C.message : String(C)
        });
      }
    },
    addCustomExemption: async (r) => {
      const u = r.trim();
      if (!u) return !1;
      const v = u.startsWith("*.") ? u.slice(1) : u;
      if (!/^\.?[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$/.test(v))
        return g({ exemptError: i(c.locale, "invalidExtFmt") }), !1;
      g({ exemptError: "" });
      try {
        const C = await n.request("/api/exemptions", { action: "add", ext: v }), E = Array.isArray(C.exemptions) ? C.exemptions : Array.from(/* @__PURE__ */ new Set([...c.customExtensions, v]));
        try {
          s?.setItem(qe, JSON.stringify(E));
        } catch {
        }
        return g({ customExtensions: E }), !0;
      } catch (C) {
        return g({ exemptError: C instanceof Error ? C.message : String(C) }), !1;
      }
    },
    removeCustomExemption: async (r) => {
      g({ exemptError: "" });
      try {
        const u = await n.request("/api/exemptions", { action: "remove", ext: r }), v = Array.isArray(u.exemptions) ? u.exemptions : c.customExtensions.filter((C) => C !== r);
        try {
          s?.setItem(qe, JSON.stringify(v));
        } catch {
        }
        g({ customExtensions: v });
      } catch (u) {
        g({ exemptError: u instanceof Error ? u.message : String(u) });
      }
    },
    resetExemptions: async () => {
      const r = [...un];
      try {
        s?.setItem(yt, JSON.stringify(r)), s?.setItem(qe, JSON.stringify([]));
      } catch {
      }
      g({ activeCategories: r, customExtensions: [], exemptError: "" }), await Promise.allSettled([n.request("/api/exemptions", { action: "reset" })]);
    },
    // Band 5: Lifecycle Gates & Engine Health
    toggleCliFilter: async () => {
      const r = c.cliFilterEnabled, u = !r;
      g({ cliFilterEnabled: u });
      try {
        const v = await n.request("/api/cli-filter", { enabled: u });
        g({ cliFilterEnabled: v.enabled });
      } catch {
        g({ cliFilterEnabled: r });
      }
    },
    toggleReadDedup: async () => {
      const r = c.readDedupEnabled, u = !r;
      g({ readDedupEnabled: u });
      try {
        const v = await n.request("/api/read-dedup", { enabled: u });
        g({ readDedupEnabled: v.enabled });
      } catch {
        g({ readDedupEnabled: r });
      }
    },
    runMaintenance: async (r) => {
      g({ maintenanceStatus: "running", maintenanceReclaimedBytes: 0 });
      try {
        const u = await n.request("/api/maintenance", { action: r });
        "checkpointStatus" in u ? g({
          maintenanceStatus: u.checkpointStatus === "busy" ? "deferred" : "ok"
        }) : g({ maintenanceStatus: "ok" }), await ae(!0);
      } catch {
        g({ maintenanceStatus: "error" });
      }
    },
    // Frameless Dynamic Island & Popout Companion
    expandFramelessIsland: se,
    collapseFramelessIsland: le,
    handleFramelessCapsuleClick: () => {
      c.isFramelessIsland && (Date.now() < _ || (re = 0, se({ lock: !1 })));
    },
    handleFramelessDragMouseDown: (r = 1) => {
      if (c.isFramelessIsland) {
        if (c.islandExpanded && r >= 2) {
          const u = !c.islandLocked;
          g({ islandLocked: u }), ee({ type: "setLocked", locked: u }, o ?? void 0);
          return;
        }
        _ = Date.now() + 350, ee({ type: "startDrag" }, o ?? void 0);
      }
    },
    toggleFramelessLock: () => {
      if (!c.isFramelessIsland) return;
      const r = !c.islandLocked;
      g({ islandLocked: r }), ee({ type: "setLocked", locked: r }, o ?? void 0), r && !c.islandExpanded && se({ lock: !0 });
    },
    toggleFramelessHostOnly: async () => {
      if (!c.isFramelessIsland) return;
      const r = !c.islandHostOnly;
      try {
        const u = await n.request("/api/popout", { action: "setHostOnly", enabled: r });
        g({ islandHostOnly: u.hostOnly }), ee({ type: "setHostOnly", enabled: u.hostOnly }, o ?? void 0);
      } catch {
      }
    },
    toggleFramelessShowQuota: async () => {
      if (!c.isFramelessIsland) return;
      const r = !c.popoutShowQuota;
      try {
        const u = await n.request("/api/popout", { action: "setShowQuota", enabled: r });
        g({ popoutShowQuota: u.showQuota }), ue(!1, !0);
      } catch {
      }
    },
    toggleFramelessAutoLaunch: async () => {
      if (!c.isFramelessIsland) return;
      const r = !c.islandAutoLaunch;
      try {
        const u = await n.request("/api/popout", { action: "setAutoLaunch", enabled: r });
        g({ islandAutoLaunch: u.autoLaunch });
      } catch {
      }
    },
    closeFramelessIsland: () => {
      if (!ee({ type: "close" }, o ?? void 0))
        try {
          o?.close?.();
        } catch {
        }
    },
    quickCopyPopoutHandoff: async (r) => {
      if (!c.popoutQuickBusyKind) {
        g({ popoutQuickBusyKind: r });
        try {
          const u = await Le(
            "brief",
            (v) => r === "prompt" ? cn(v, c.locale, c.handoffGreeting) : r === "compact" ? dn(v, c.locale) : v.markdown
          );
          g({
            popoutQuickBusyKind: "",
            popoutQuickCopyStatus: u ? r : "error"
          }), setTimeout(() => g({ popoutQuickCopyStatus: null }), 2e3);
        } catch {
          g({ popoutQuickBusyKind: "", popoutQuickCopyStatus: "error" });
        }
      }
    }
  };
}
function Wa({ state: t, store: n }) {
  const { locale: e } = t, s = t.stats?.starPrompt;
  if (!!!(s && s.shouldShow && s.state === "pending" && !t.starBannerDismissed))
    return null;
  const p = Number(s?.lifetimeSavedBytes ?? s?.milestoneSavedBytes ?? 0), f = p > 0 ? i(e, "starBannerMsgSavings", { savedText: Q(p) }) : i(e, "starBannerMsgAudit");
  return /* @__PURE__ */ a(
    "section",
    {
      id: "star-milestone-banner",
      class: "star-banner",
      role: "region",
      "aria-label": i(e, "starBannerRegionLabel"),
      "data-popout-hide": "true",
      children: [
        /* @__PURE__ */ a("div", { id: "star-banner-msg", class: "star-banner-msg", children: f }),
        /* @__PURE__ */ a("div", { id: "star-banner-actions", class: "star-banner-actions", children: [
          /* @__PURE__ */ a(
            "a",
            {
              id: "star-banner-open-btn",
              href: "https://github.com/zou172866/Antigravity-agy-dart",
              target: "_blank",
              rel: "noopener noreferrer",
              class: "btn btn-primary btn-sm",
              onClick: () => void n.handleStarBannerAction("clicked"),
              children: i(e, "starBannerOpenBtn")
            }
          ),
          /* @__PURE__ */ a(
            "button",
            {
              id: "star-banner-dismiss-btn",
              type: "button",
              class: "btn btn-ghost btn-sm",
              onClick: () => void n.handleStarBannerAction("dismissed"),
              children: i(e, "starBannerDismissBtn")
            }
          ),
          /* @__PURE__ */ a(
            "button",
            {
              id: "star-banner-copy-cli-btn",
              type: "button",
              class: "star-cli-link",
              title: i(e, "starBannerCopyCliTip"),
              onClick: () => void n.handleStarBannerAction("copied_cli"),
              children: i(e, "starBannerCopyCliBtn")
            }
          ),
          t.starCopyStatus && /* @__PURE__ */ a("span", { id: "star-banner-feedback", class: "star-banner-feedback", children: t.starCopyStatus === "copied" ? i(e, "starBannerCopiedNotice") : i(e, "starBannerCopyFailedNotice", { cmd: $n }) })
        ] })
      ]
    }
  );
}
const za = [
  { id: "kv-cache-card", fullKey: "navCtxOverview", shortKey: "navCtxShort" },
  { id: "safety-audit-card", fullKey: "navSafetyMonitor", shortKey: "navSafetyShort" },
  { id: "watchdog-card", fullKey: "navWatchdog", shortKey: "navWatchdogShort" },
  { id: "savings-breakdown-card", fullKey: "navSavings", shortKey: "navSavingsShort" },
  { id: "search-inspector-card", fullKey: "navSearch", shortKey: "navSearchShort" },
  { id: "exempt-accordion", fullKey: "navExempt", shortKey: "navExemptShort" },
  { id: "gates-health-accordion", fullKey: "navHealth", shortKey: "navHealthShort" }
], bt = {
  macaron: "paletteMacaron",
  sakura: "paletteSakura",
  unit00: "paletteUnit00",
  kairos: "paletteKairos",
  pandora: "palettePandora",
  echo3: "paletteEcho3",
  candy: "paletteCandy",
  classic: "paletteClassic"
}, vn = {
  auto: "themeModeAutoShort",
  light: "themeModeLight",
  mocha: "themeModeMochaShort"
}, yn = [
  { id: "auto", key: "updateSourceAuto" },
  { id: "official", key: "updateSourceOfficial" },
  { id: "cn", key: "updateSourceCn" }
];
function kn(t) {
  return t <= 15 ? "quota-mini-fill is-danger" : t <= 35 ? "quota-mini-fill is-warn" : "quota-mini-fill";
}
function Va(t) {
  if (typeof t != "string") return "";
  const n = t.trim();
  if (!n.startsWith("https://")) return "";
  try {
    const e = new URL(n);
    return e.protocol !== "https:" || e.username || e.password ? "" : e.toString();
  } catch {
    return "";
  }
}
function ja({ state: t, store: n }) {
  const { locale: e } = t, o = na(null), [s, l] = It(!1);
  We(() => {
    const b = o.current;
    if (!b || typeof ResizeObserver > "u") return;
    const V = new ResizeObserver((ne) => {
      const F = ne[0]?.contentRect?.width ?? 800;
      l(F < 560);
    });
    return V.observe(b), () => V.disconnect();
  }, []);
  const p = t.quota && "quota" in t.quota ? t.quota.quota : t.island?.quota, f = p?.gemini ?? p?.thirdParty ?? null, y = f?.fiveHour?.remainingPct, h = f?.weekly?.remainingPct, k = f?.fiveHour?.resetAtMs ?? 0, S = f?.weekly?.resetAtMs ?? 0, d = typeof y == "number" || typeof h == "number", m = !!t.island?.keepalive?.enabled, w = t.island?.keepalive?.usedCount ?? 0, B = t.island?.keepalive?.maxCount ?? t.globalKeepaliveMax ?? 0, c = t.island?.activeConversationTitle?.trim() ?? "", x = t.autoFollow ? c ? i(e, "autoFollowOnWithTargetLabel", { target: c }) : i(e, "autoFollowOnLabel") : c ? i(e, "autoFollowLockedWithTargetLabel", { target: c }) : i(e, "autoFollowLockedLabel"), T = t.versionStatus, M = !!(T && T.ok && !("error" in T)) && T && T.status === "update" && "latestVersion" in T && !!T.latestVersion, q = T && T.ok && "releaseUrl" in T ? Va(T.releaseUrl) : "", I = T && "error" in T ? T.error : "", z = !t.versionBannerDismissed && (!!M || !!I || !!t.versionInstalledMessage || !!t.versionUpdateError), N = t.disconnected ? i(e, "disconnected") : t.refreshing || t.loading ? i(e, "updating") : i(e, "updatedAt", {
    t: t.lastUpdatedMs ? new Date(t.lastUpdatedMs).toLocaleTimeString([], {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit"
    }) : "--"
  }), G = t.scope === "app" ? i(e, "scopeBannerApp") : t.scope === "lifetime" ? i(e, "scopeBannerLifetime") : i(e, "scopeBannerConv"), A = t.popoutState === "opening" ? i(e, "popoutOpeningLabel") : t.popoutState === "opened" ? i(e, "popoutOpenedLabel") : t.popoutState === "focused" ? i(e, "popoutFocusedLabel") : t.popoutState === "failed" ? i(e, "popoutFailedLabel") : i(e, "popoutOpenLabel");
  return /* @__PURE__ */ a("header", { class: "topbar", role: "banner", children: [
    /* @__PURE__ */ a("div", { class: "topbar-row", children: [
      /* @__PURE__ */ a("div", { class: "topbar-left", children: [
        /* @__PURE__ */ a("h1", { class: "brand-title", children: [
          /* @__PURE__ */ a("span", { class: "brand-dot", "aria-hidden": "true" }),
          /* @__PURE__ */ a("span", { "data-i18n": "appTitle", children: i(e, "appTitle") })
        ] }),
        /* @__PURE__ */ a(
          "span",
          {
            id: "dashboard-version",
            class: "version-pill",
            title: i(e, "versionTip"),
            children: t.version
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "version-check-btn",
            type: "button",
            class: "btn btn-sm",
            disabled: t.versionChecking,
            title: i(e, "versionCheckTip"),
            onClick: () => void n.checkForUpdates(),
            "data-popout-hide": "true",
            children: t.versionChecking ? i(e, "versionCheckingBtn") : M && T && "latestVersion" in T && T.latestVersion ? i(e, "versionUpdateAvailableBtn", { version: T.latestVersion }) : i(e, "versionCheckBtn")
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "auto-update-install-btn",
            type: "button",
            class: `toggle-chip ${t.autoUpdateEnabled ? "is-on" : ""}`,
            "aria-pressed": t.autoUpdateEnabled,
            "data-enabled": t.autoUpdateEnabled ? "1" : "0",
            title: i(e, "autoUpdateInstallTip"),
            onClick: () => void n.toggleAutoUpdate(),
            "data-popout-hide": "true",
            children: [
              i(e, "autoUpdateInstallLabel"),
              ":",
              " ",
              i(e, t.autoUpdateEnabled ? "stateOn" : "stateOff")
            ]
          }
        ),
        /* @__PURE__ */ a("div", { class: "fold-wrap", id: "update-source-fold", "data-popout-hide": "true", children: [
          /* @__PURE__ */ a(
            "button",
            {
              id: "update-source-btn",
              type: "button",
              class: "btn btn-sm",
              "aria-expanded": t.updateSourceMenuOpen,
              title: i(e, "updateSourceTip"),
              onClick: () => n.setUpdateSourceMenuOpen(!t.updateSourceMenuOpen),
              children: [
                i(e, "updateSourceTip"),
                ":",
                " ",
                i(
                  e,
                  yn.find((b) => b.id === t.updateSource)?.key ?? "updateSourceAuto"
                )
              ]
            }
          ),
          t.updateSourceMenuOpen && /* @__PURE__ */ a("div", { class: "fold-menu", id: "update-source-menu", role: "menu", children: [
            /* @__PURE__ */ a("div", { class: "fold-section-title", children: i(e, "updateSourceTip") }),
            yn.map((b) => /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                role: "menuitemradio",
                "aria-checked": t.updateSource === b.id,
                class: `appearance-option ${t.updateSource === b.id ? "is-active" : ""}`,
                onClick: () => n.setUpdateSource(b.id),
                children: i(e, b.key)
              },
              b.id
            ))
          ] })
        ] })
      ] }),
      /* @__PURE__ */ a("div", { class: "topbar-right", children: [
        /* @__PURE__ */ a(
          "button",
          {
            id: "quota-header-card",
            type: "button",
            class: "quota-header-card",
            title: t.quotaRefreshing ? i(e, "quotaTipRefreshing") : t.quotaStale ? i(e, "quotaTipStale") : i(e, "quotaTipSynced", {
              ago: da(t.quotaFetchedAtMs, e)
            }),
            onClick: () => void n.refreshQuota(),
            children: [
              /* @__PURE__ */ a(
                "span",
                {
                  class: `quota-dot ${t.quotaRefreshing ? "is-busy" : t.quotaStale ? "is-stale" : ""}`,
                  "aria-hidden": "true"
                }
              ),
              d ? /* @__PURE__ */ a(ke, { children: [
                /* @__PURE__ */ a("span", { class: "quota-window-item tabular", children: [
                  /* @__PURE__ */ a("span", { children: i(e, "quota5hShort") }),
                  /* @__PURE__ */ a("span", { class: "quota-mini-bar", children: /* @__PURE__ */ a(
                    "span",
                    {
                      class: kn(y ?? 100),
                      style: { width: `${Math.max(0, Math.min(100, y ?? 100))}%` }
                    }
                  ) }),
                  /* @__PURE__ */ a("span", { children: [
                    y ?? "--",
                    "%"
                  ] }),
                  /* @__PURE__ */ a("span", { children: Ze(k, y ?? 100, e) })
                ] }),
                /* @__PURE__ */ a("span", { class: "quota-window-item tabular", "data-popout-hide": "true", children: [
                  /* @__PURE__ */ a("span", { children: i(e, "quotaWkShort") }),
                  /* @__PURE__ */ a("span", { class: "quota-mini-bar", children: /* @__PURE__ */ a(
                    "span",
                    {
                      class: kn(h ?? 100),
                      style: { width: `${Math.max(0, Math.min(100, h ?? 100))}%` }
                    }
                  ) }),
                  /* @__PURE__ */ a("span", { children: [
                    h ?? "--",
                    "%"
                  ] }),
                  /* @__PURE__ */ a("span", { children: Ze(S, h ?? 100, e) })
                ] })
              ] }) : /* @__PURE__ */ a("span", { children: i(e, "quotaClickRefreshTip") })
            ]
          }
        ),
        /* @__PURE__ */ a(
          "button",
          {
            id: "auto-follow-chip",
            type: "button",
            class: `toggle-chip ${t.autoFollow ? "is-on" : ""}`,
            "aria-pressed": t.autoFollow,
            title: i(e, t.autoFollow ? "autoFollowOnTip" : "autoFollowLockedTip"),
            onClick: () => void n.toggleAutoFollow(),
            children: x
          }
        ),
        /* @__PURE__ */ a(
          "div",
          {
            id: "kv-keepalive-group",
            class: `keepalive-group ${m ? "is-on" : ""}`,
            children: [
              /* @__PURE__ */ a(
                "button",
                {
                  id: "kv-keepalive-toggle-btn",
                  type: "button",
                  class: "keepalive-pill-btn",
                  title: i(e, "kvKeepaliveTip"),
                  onClick: () => void n.setTtlKeepalive({
                    enabled: !m,
                    maxCount: Math.max(1, B || 3)
                  }),
                  children: [
                    /* @__PURE__ */ a("span", { class: "keepalive-dot", "aria-hidden": "true" }),
                    /* @__PURE__ */ a("span", { children: [
                      i(e, "kvKeepaliveLabel"),
                      " (",
                      w,
                      "/",
                      B,
                      ")"
                    ] })
                  ]
                }
              ),
              /* @__PURE__ */ a(
                "button",
                {
                  id: "kv-keepalive-menu-btn",
                  type: "button",
                  class: "keepalive-action-btn",
                  "aria-expanded": t.keepaliveMenuOpen,
                  onClick: () => n.setKeepaliveMenuOpen(!t.keepaliveMenuOpen),
                  children: "▾"
                }
              ),
              t.keepaliveMenuOpen && /* @__PURE__ */ a("div", { class: "fold-menu", id: "kv-keepalive-popover", role: "menu", children: [
                /* @__PURE__ */ a("div", { class: "fold-section-title", children: i(e, "kvKeepaliveMaxTip") }),
                /* @__PURE__ */ a("div", { class: "theme-mode-row", children: [1, 3, 5, 10].map((b) => /* @__PURE__ */ a(
                  "button",
                  {
                    type: "button",
                    class: `appearance-option ${B === b ? "is-active" : ""}`,
                    onClick: () => {
                      n.setKeepaliveMenuOpen(!1), n.setTtlKeepalive({ enabled: !0, maxCount: b });
                    },
                    children: [
                      b,
                      "×"
                    ]
                  },
                  b
                )) }),
                /* @__PURE__ */ a("div", { class: "theme-mode-row", children: [
                  /* @__PURE__ */ a(
                    "button",
                    {
                      type: "button",
                      class: "appearance-option",
                      onClick: () => {
                        n.setKeepaliveMenuOpen(!1), n.setTtlKeepalive({ resetCount: !0 });
                      },
                      children: i(e, "kvKeepaliveResetTip")
                    }
                  ),
                  /* @__PURE__ */ a(
                    "button",
                    {
                      type: "button",
                      class: "appearance-option",
                      onClick: () => {
                        n.setKeepaliveMenuOpen(!1), n.setTtlKeepalive({ followGlobal: !0 });
                      },
                      children: i(e, "kvKeepaliveFollowBtn")
                    }
                  )
                ] })
              ] })
            ]
          }
        ),
        t.isPopoutWindow ? /* @__PURE__ */ a(
          "button",
          {
            id: "popout-pin-btn",
            type: "button",
            class: `toggle-chip ${t.popoutPinned ? "is-on" : ""}`,
            "aria-pressed": t.popoutPinned,
            title: i(e, t.popoutPinned ? "popoutPinOnTip" : "popoutPinOffTip"),
            onClick: () => void n.togglePopoutPin(),
            children: t.popoutPinned ? "Pinned" : "Pin"
          }
        ) : /* @__PURE__ */ a(
          "button",
          {
            id: "popout-window-btn",
            type: "button",
            class: "btn btn-sm",
            title: i(e, "popoutOpenTip"),
            onClick: () => void n.openPopoutWindow(),
            "data-popout-hide": "true",
            children: [
              /* @__PURE__ */ a(ka, {}),
              /* @__PURE__ */ a("span", { children: A })
            ]
          }
        ),
        /* @__PURE__ */ a(
          "a",
          {
            id: "github-star-link",
            class: "btn btn-sm",
            href: "https://github.com/zou172866/Antigravity-agy-dart",
            target: "_blank",
            rel: "noopener noreferrer",
            title: i(e, "starHeaderTip"),
            "data-popout-hide": "true",
            onClick: () => void n.handleStarBannerAction("clicked"),
            children: [
              /* @__PURE__ */ a(ya, {}),
              /* @__PURE__ */ a("span", { children: i(e, "starHeaderLabel") })
            ]
          }
        ),
        /* @__PURE__ */ a("div", { class: "seg-toggle", role: "group", "aria-label": "Language", children: [
          /* @__PURE__ */ a(
            "button",
            {
              id: "lang-zh-btn",
              type: "button",
              class: `seg-btn ${e === "zh" ? "is-active" : ""}`,
              "aria-pressed": e === "zh",
              onClick: () => void n.setLocale("zh"),
              children: "中文"
            }
          ),
          /* @__PURE__ */ a(
            "button",
            {
              id: "lang-en-btn",
              type: "button",
              class: `seg-btn ${e === "en" ? "is-active" : ""}`,
              "aria-pressed": e === "en",
              onClick: () => void n.setLocale("en"),
              children: "EN"
            }
          )
        ] }),
        /* @__PURE__ */ a("div", { class: "fold-wrap", id: "appearance-menu-fold", children: [
          /* @__PURE__ */ a(
            "button",
            {
              id: "appearance-menu-btn",
              type: "button",
              class: "btn btn-sm",
              "aria-expanded": t.appearanceMenuOpen,
              "aria-label": i(e, "appearanceMenuLabel"),
              title: i(e, "appearanceMenuTip", {
                palette: i(e, bt[t.palette]),
                mode: i(e, vn[t.themeMode])
              }),
              onClick: () => n.setAppearanceMenuOpen(!t.appearanceMenuOpen),
              children: [
                /* @__PURE__ */ a(an, { palette: t.palette }),
                /* @__PURE__ */ a("span", { children: i(e, bt[t.palette]) })
              ]
            }
          ),
          t.appearanceMenuOpen && /* @__PURE__ */ a("div", { class: "fold-menu", id: "appearance-menu", role: "dialog", children: [
            /* @__PURE__ */ a("div", { children: [
              /* @__PURE__ */ a("div", { class: "fold-section-title", children: i(e, "appearancePaletteSection") }),
              /* @__PURE__ */ a("div", { class: "appearance-grid", children: nt.map((b) => /* @__PURE__ */ a(
                "button",
                {
                  id: `appearance-palette-${b}`,
                  type: "button",
                  class: `appearance-option ${t.palette === b ? "is-active" : ""}`,
                  "aria-pressed": t.palette === b,
                  onClick: () => void n.selectPalette(b),
                  children: [
                    /* @__PURE__ */ a("span", { class: "appearance-swatch", "aria-hidden": "true", children: /* @__PURE__ */ a(an, { palette: b }) }),
                    /* @__PURE__ */ a("span", { class: "appearance-option-label", children: i(e, bt[b]) }),
                    /* @__PURE__ */ a("span", { class: "appearance-option-check", "aria-hidden": "true", children: t.palette === b ? "✓" : "" })
                  ]
                },
                b
              )) })
            ] }),
            /* @__PURE__ */ a("div", { children: [
              /* @__PURE__ */ a("div", { class: "fold-section-title", children: i(e, "appearanceThemeSection") }),
              /* @__PURE__ */ a("div", { class: "theme-mode-row", children: _a.map((b) => /* @__PURE__ */ a(
                "button",
                {
                  id: `appearance-theme-${b}`,
                  type: "button",
                  class: `appearance-option ${t.themeMode === b ? "is-active" : ""}`,
                  "aria-pressed": t.themeMode === b,
                  onClick: () => void n.selectThemeMode(b),
                  children: i(e, vn[b])
                },
                b
              )) })
            ] })
          ] })
        ] })
      ] })
    ] }),
    z && /* @__PURE__ */ a(
      "div",
      {
        id: "version-update-banner",
        class: `version-update-banner ${I || t.versionUpdateError ? "is-error" : ""}`,
        role: "status",
        children: [
          /* @__PURE__ */ a("span", { children: t.versionUpdateError ? i(e, "errorPrefix", { msg: t.versionUpdateError }) : t.versionInstalledMessage ? t.versionInstalledMessage : I ? i(e, "errorPrefix", { msg: I }) : T && T.ok && "currentVersion" in T && "latestVersion" in T && M ? i(e, "versionAvailable", {
            current: T.currentVersion ?? t.version,
            latest: T.latestVersion ?? ""
          }) : i(e, "versionUpToDate", { version: t.version }) }),
          /* @__PURE__ */ a("div", { class: "card-actions", children: [
            M && !t.versionInstalledMessage && /* @__PURE__ */ a(
              "button",
              {
                id: "version-update",
                type: "button",
                class: "btn btn-sm btn-primary",
                disabled: t.versionInstalling,
                onClick: () => void n.installUpdate(),
                children: i(e, t.versionInstalling ? "versionUpdatingBtn" : "versionUpdateBtn")
              }
            ),
            q && /* @__PURE__ */ a(
              "a",
              {
                class: "btn btn-sm",
                href: q,
                target: "_blank",
                rel: "noopener noreferrer",
                children: i(e, "versionReleaseBtn")
              }
            ),
            /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                class: "btn btn-sm btn-ghost",
                onClick: () => n.dismissVersionBanner(),
                children: i(e, "versionDismissBtn")
              }
            )
          ] })
        ]
      }
    ),
    /* @__PURE__ */ a("div", { class: "topbar-subrow", children: [
      /* @__PURE__ */ a(
        "nav",
        {
          ref: o,
          class: `section-jump-strip ${s ? "is-compact" : ""}`,
          "data-section-jump-strip": "true",
          "aria-label": i(e, "sectionNavTip"),
          "data-popout-hide": "true",
          children: za.map((b) => {
            const V = t.activeSection === b.id;
            return /* @__PURE__ */ a(
              "a",
              {
                href: `#${b.id}`,
                "data-nav-target": b.id,
                class: `section-jump-chip ${V ? "is-active" : ""}`,
                "aria-current": V ? "true" : void 0,
                onClick: (ne) => {
                  ne.preventDefault(), n.jumpToSection(b.id);
                },
                children: [
                  /* @__PURE__ */ a("span", { class: "jump-label-full", children: i(e, b.fullKey) }),
                  /* @__PURE__ */ a("span", { class: "jump-label-short", children: i(e, b.shortKey) })
                ]
              },
              b.id
            );
          })
        }
      ),
      /* @__PURE__ */ a("div", { id: "scope-switcher-row", class: "scope-switcher-row", "data-popout-hide": "true", children: [
        /* @__PURE__ */ a("div", { class: "scope-label-group", children: [
          /* @__PURE__ */ a("span", { class: "scope-label", children: i(e, "showingStatsFor") }),
          /* @__PURE__ */ a("div", { class: "seg-toggle", role: "group", "aria-label": i(e, "showingStatsFor"), children: [
            ["conversation", "scopeConv", "scopeConvTip"],
            ["app", "scopeApp", "scopeAppTip"],
            ["lifetime", "scopeLifetime", "scopeLifetimeTip"]
          ].map(([b, V, ne]) => /* @__PURE__ */ a(
            "button",
            {
              id: `scope-${b}-btn`,
              type: "button",
              class: `seg-btn ${t.scope === b ? "is-active" : ""}`,
              "aria-pressed": t.scope === b,
              title: i(e, ne),
              onClick: () => void n.setScope(b),
              children: i(e, V)
            },
            b
          )) }),
          /* @__PURE__ */ a("span", { class: "scope-banner-badge", children: G })
        ] }),
        /* @__PURE__ */ a("div", { class: "freshness-bar", children: [
          /* @__PURE__ */ a(
            "span",
            {
              class: `freshness-dot ${t.disconnected ? "is-disconnected" : t.refreshing ? "is-busy" : ""}`,
              "aria-hidden": "true"
            }
          ),
          /* @__PURE__ */ a("span", { id: "last-updated-text", class: "tabular", children: N }),
          /* @__PURE__ */ a(
            "button",
            {
              id: "refresh-now-btn",
              type: "button",
              class: "btn btn-sm btn-ghost",
              disabled: t.refreshing,
              onClick: () => void n.refreshAll(!0),
              children: [
                /* @__PURE__ */ a(Ft, {}),
                /* @__PURE__ */ a("span", { children: i(e, t.refreshing ? "refreshingBtn" : "refreshBtn") })
              ]
            }
          )
        ] })
      ] })
    ] })
  ] });
}
const Qa = {
  llm_low_ctx: "wdBucketLlmLow",
  llm_high_ctx: "wdBucketLlmHigh",
  llm_compact: "wdBucketLlmCompact",
  llm_multimodal_high_ctx: "wdBucketLlmMedia",
  llm_reasoning: "wdBucketLlmReasoning",
  llm_ultra_high_ctx: "wdBucketLlmUltraHigh",
  llm_reasoning_compound: "wdBucketLlmCompound",
  subagent_llm: "wdBucketSubagentLlm",
  tool_sync_cmd: "wdBucketToolCmd",
  tool_mcp_long: "wdBucketToolMcpLong",
  tool_mcp_fast: "wdBucketToolMcpFast",
  tool_read: "wdBucketToolRead",
  tool_host: "wdBucketToolHost",
  subagent_bg: "wdBucketBg"
}, Ya = {
  webhook: "rnChannelWebhook",
  telegram: "rnChannelTelegram",
  feishu: "rnChannelFeishu",
  dingtalk: "rnChannelDingtalk",
  bark: "rnChannelBark",
  ntfy: "rnChannelNtfy"
}, Ja = {
  stall: "rnEventStall",
  safety_monitor: "rnEventSafety",
  watermark_critical: "rnEventWatermark",
  keepalive_exhausted: "rnEventKeepalive"
};
function bn(t, n) {
  switch (n) {
    case "LLM_INFLIGHT":
      return i(t, "wdPhaseLlm");
    case "TOOL_RUNNING":
      return i(t, "wdPhaseTool");
    case "SUBAGENT_BG":
      return i(t, "wdPhaseBg");
    case "IDLE":
    default:
      return i(t, "wdPhaseIdle");
  }
}
function Za(t, n) {
  if (t.length === 0) return null;
  if (n) {
    const s = t.find((l) => l.conversationId === n);
    if (s) return s;
  }
  const e = t.find((s) => s.severity === "stalled" || s.severity === "suspect");
  if (e) return e;
  const o = t.find((s) => s.phase !== "IDLE");
  return o || (t[0] ?? null);
}
function Xa({ state: t, store: n }) {
  const { locale: e } = t, o = t.watchdog, s = o, l = t.watchdogGuardOverride ?? (o ? o.enabled : !0), p = s?.desktopNotifyEnabled !== void 0 ? s.desktopNotifyEnabled : t.watchdogDesktopNotify, f = o?.sessions ?? [], y = !t.autoFollow && t.lockedConversationId || t.island?.activeConversationId || t.stats?.sessionId || "", h = l ? Za(f, y) : null, k = h, S = !h || h.phase === "IDLE", d = h?.severity ?? "idle", m = e === "zh" ? "：" : ": ";
  let w = "badge is-ok", B = i(e, "wdSevIdle");
  l ? !S && h && (d === "stalled" ? (w = "badge is-danger", B = i(e, "wdSevStalled")) : d === "suspect" ? (w = "badge is-warn", B = i(e, "wdSevSuspect")) : d === "snoozed" ? (w = "badge is-accent", B = i(e, "wdSevSnoozed")) : (w = "badge is-ok", B = i(e, "wdSevActive"))) : (w = "badge", B = i(e, "wdSevOff"));
  const c = Math.max(0, Math.round(h?.silentSec ?? 0)), x = Math.max(0, Math.round(h?.stalledSec ?? 0)), T = Math.max(
    5,
    Math.round(h?.suspectSec ?? (x > 0 ? x * 0.6 : 60))
  ), P = x > 0 ? Math.max(0, Math.min(100, c / x * 100)) : 0, M = l && !!(h && h.phase !== "IDLE" && (d === "suspect" || d === "stalled")), q = k?.diagnosis && (e === "zh" ? k.diagnosis.labelZh : k.diagnosis.label) ? (e === "zh" ? k.diagnosis.labelZh : k.diagnosis.label) ?? "" : h ? bn(e, h.phase) : i(e, "wdDefaultCauseLabel"), z = (k?.diagnosis && (e === "zh" ? k.diagnosis.tipsZh : k.diagnosis.tips) ? (e === "zh" ? k.diagnosis.tipsZh : k.diagnosis.tips) ?? [] : [i(e, "wdDefaultTipCheck"), i(e, "wdDefaultTipCompact")]).slice(0, 2), N = l ? f.filter(
    (_) => _.conversationId !== h?.conversationId && (_.severity === "stalled" || _.severity === "suspect")
  ) : [], G = f.filter((_) => !_.isSubagent).slice(0, 8), A = G.length >= 2 || G.length >= 1 && G.some((_) => _.conversationId !== y), b = t.remoteNotify, V = b.enabled ? b.circuitRetryInSec > 0 ? i(e, "rnStatusCircuitOpen", { s: b.circuitRetryInSec }) : b.configured ? i(e, "rnStatusOn", { ch: i(e, Ya[b.channel]) }) : i(e, "rnStatusUnconfigured") : i(e, "rnStatusOff"), ne = b.enabled ? b.circuitRetryInSec > 0 || !b.configured ? "badge is-warn" : "badge is-ok" : "badge", F = b.channel, K = F !== "telegram", re = F === "telegram" || F === "ntfy";
  return /* @__PURE__ */ a(
    "section",
    {
      id: "watchdog-card",
      "data-band": "watchdog",
      class: "card",
      "data-popout-hide": "true",
      children: [
        /* @__PURE__ */ a("div", { class: "card-head", children: [
          /* @__PURE__ */ a("div", { class: "card-title-group", children: /* @__PURE__ */ a("h2", { class: "card-title", children: i(e, "wdCardTitle") }) }),
          /* @__PURE__ */ a("div", { class: "card-actions", children: [
            /* @__PURE__ */ a(
              "button",
              {
                id: "wd-notify-btn",
                type: "button",
                class: `toggle-chip ${p ? "is-on" : ""}`,
                "data-enabled": p ? "1" : "0",
                "aria-pressed": p,
                title: i(e, "wdNotifyTip"),
                onClick: () => void n.toggleWatchdogDesktopNotify(),
                children: [
                  i(e, "wdNotifyLabel"),
                  m,
                  i(e, p ? "stateOn" : "stateOff")
                ]
              }
            ),
            /* @__PURE__ */ a(
              "button",
              {
                id: "wd-enable-btn",
                type: "button",
                class: `toggle-chip ${l ? "is-on" : ""}`,
                "data-enabled": l ? "1" : "0",
                "aria-pressed": l,
                title: i(e, "wdEnableTip"),
                onClick: () => void n.toggleWatchdogGuard(),
                children: [
                  i(e, "wdEnableLabel"),
                  m,
                  i(e, l ? "stateOn" : "stateOff")
                ]
              }
            )
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "meta-strip", children: [
          /* @__PURE__ */ a("span", { id: "wd-severity-badge", class: w, children: B }),
          (!l || S) && /* @__PURE__ */ a("span", { id: "wd-status-hint", class: "wd-status-hint", children: l ? h?.subphase === "stopped_bg_pending" ? i(e, "wdHintIdleBg") : i(e, "wdHintIdle") : i(e, "wdHintOff") }),
          l && !S && h && /* @__PURE__ */ a(ke, { children: [
            /* @__PURE__ */ a(
              "span",
              {
                id: "wd-phase-badge",
                class: `badge ${h.phase === "SUBAGENT_BG" ? "is-accent" : ""}`,
                children: bn(e, h.phase)
              }
            ),
            /* @__PURE__ */ a(
              "span",
              {
                id: "wd-bucket-badge",
                class: "badge",
                title: [h.workspaceLabel, h.convTitle, h.conversationId].filter(Boolean).join(" · "),
                children: [
                  (() => {
                    const _ = k?.bucket ? Qa[k.bucket] : void 0;
                    return _ ? i(e, _) : h.subphase || h.phase;
                  })(),
                  h.contextTokens > 0 ? ` · ${Math.round(h.contextTokens / 1e3)}k` : "",
                  h.isSubagent ? ` · ${i(e, "wdSubagentTag")}` : ""
                ]
              }
            ),
            h.activeTool && /* @__PURE__ */ a(
              "span",
              {
                id: "wd-tool-badge",
                class: "badge is-accent",
                title: h.activeToolSummary || h.activeTool,
                children: [
                  h.activeTool,
                  h.activeToolSummary ? `: ${h.activeToolSummary.slice(0, 42)}` : ""
                ]
              }
            )
          ] }),
          l && k?.transcriptGrowing && /* @__PURE__ */ a("span", { id: "wd-meta-extra", class: "badge is-ok", children: i(e, "wdTranscriptGrowing") }),
          l && !k?.transcriptGrowing && (s?.sleepGuard?.triggeredCount ?? 0) > 0 && /* @__PURE__ */ a("span", { id: "wd-meta-extra", class: "badge is-accent", children: i(e, "wdSleepGuardTag") })
        ] }),
        l && !S && x > 0 && /* @__PURE__ */ a("div", { id: "wd-timer-row", class: "kv-ttl-box", children: [
          /* @__PURE__ */ a("div", { class: "kv-ttl-head", children: [
            /* @__PURE__ */ a("span", { id: "wd-timer-label", children: i(e, "wdSilenceLabel") }),
            /* @__PURE__ */ a(
              "span",
              {
                id: "wd-timer-text",
                class: `tabular ${d === "stalled" ? "val-danger" : d === "suspect" ? "val-warn" : "val-ok"}`,
                children: i(e, "wdTimerFmt", {
                  silent: te(c),
                  thresh: te(x),
                  warn: te(T)
                })
              }
            )
          ] }),
          /* @__PURE__ */ a("div", { id: "wd-bar-track", class: "kv-ttl-track", children: /* @__PURE__ */ a(
            "div",
            {
              id: "wd-bar-fill",
              class: `kv-ttl-fill ${d === "stalled" ? "is-cold" : d === "suspect" ? "is-warn" : ""}`,
              style: { width: `${P.toFixed(1)}%` }
            }
          ) })
        ] }),
        M && h && /* @__PURE__ */ a(
          "div",
          {
            id: "wd-rescue-box",
            class: `wd-rescue-box ${d === "stalled" ? "is-stalled" : ""}`,
            children: [
              /* @__PURE__ */ a("div", { id: "wd-cause-title", class: "wd-cause-title", children: [
                d === "stalled" ? "!" : "~",
                " ",
                q
              ] }),
              /* @__PURE__ */ a("ol", { id: "wd-tips-list", class: "wd-tips-list", children: z.map((_, $) => /* @__PURE__ */ a("li", { children: _ }, $)) }),
              /* @__PURE__ */ a("div", { class: "wd-actions-row", children: [
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "wd-copy-rescue-btn",
                    type: "button",
                    class: "btn btn-primary btn-sm",
                    onClick: () => void n.copyWatchdogRescueBrief(),
                    children: t.watchdogCopyStatus === "copied" ? i(e, "copiedBtn") : t.watchdogCopyStatus === "error" ? i(e, "copyFailedBtn") : i(e, "wdCopyRescueBtn")
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "wd-open-rescue-btn",
                    type: "button",
                    class: "btn btn-sm",
                    onClick: () => void n.openWatchdogRescueDrawer(),
                    children: i(e, "wdViewBriefBtn")
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "wd-snooze-btn",
                    type: "button",
                    class: "btn btn-ghost btn-sm",
                    onClick: () => void n.snoozeWatchdog(h.conversationId),
                    children: i(e, "wdSnoozeBtn")
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "wd-clear-btn",
                    type: "button",
                    class: "btn btn-ghost btn-sm",
                    onClick: () => void n.markWatchdogIdle(h.conversationId),
                    children: i(e, "wdMarkIdleBtn")
                  }
                )
              ] })
            ]
          }
        ),
        N.length > 0 && /* @__PURE__ */ a("div", { id: "wd-other-alerts", class: "wd-other-alerts", children: [
          /* @__PURE__ */ a("span", { children: i(e, "wdOtherAlertPrefix") }),
          N.map((_) => {
            const $ = [_.workspaceLabel, _.convTitle].filter(Boolean).join(" · ") || _.conversationId.slice(0, 8), J = i(e, _.severity === "stalled" ? "wdSevStalled" : "wdSevSuspect");
            return /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                class: `badge ${_.severity === "stalled" ? "is-danger" : "is-warn"}`,
                title: _.conversationId,
                onClick: () => void n.selectWatchdogSession(_.conversationId),
                children: [
                  $,
                  ": ",
                  J,
                  " ",
                  te(_.silentSec)
                ]
              },
              _.conversationId
            );
          })
        ] }),
        A && /* @__PURE__ */ a("div", { id: "wd-session-switcher", class: "wd-session-switcher", children: [
          /* @__PURE__ */ a("span", { children: i(e, "wdSessionsPrefix") }),
          G.map((_) => {
            const $ = _.conversationId === y, J = [_.workspaceLabel, _.convTitle].filter(Boolean).join(" · ") || _.conversationId.slice(0, 8), ie = _.contextTokens >= 1e3 ? ` · ${Math.round(_.contextTokens / 1e3)}k` : "", Z = _.severity === "stalled" ? "is-danger" : _.severity === "suspect" ? "is-warn" : _.phase !== "IDLE" ? "is-info" : "";
            return /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                class: `wd-session-pill ${Z} ${$ ? "is-current" : ""}`,
                "aria-current": $ ? "true" : void 0,
                title: i(e, $ ? "wdCurrentSessionTip" : "wdJumpTip", {
                  id: _.conversationId
                }),
                onClick: () => void n.selectWatchdogSession(_.conversationId),
                children: /* @__PURE__ */ a("span", { class: "truncate", children: [
                  J,
                  ie
                ] })
              },
              _.conversationId
            );
          })
        ] }),
        /* @__PURE__ */ a("details", { id: "remote-notify-details", class: "rn-details", children: [
          /* @__PURE__ */ a("summary", { class: "rn-summary", children: [
            /* @__PURE__ */ a("span", { class: "rn-summary-left", children: [
              /* @__PURE__ */ a("svg", { class: "accordion-chevron", fill: "none", viewBox: "0 0 24 24", stroke: "currentColor", "stroke-width": "2", "aria-hidden": "true", children: /* @__PURE__ */ a("path", { "stroke-linecap": "round", "stroke-linejoin": "round", d: "M9 5l7 7-7 7" }) }),
              /* @__PURE__ */ a("span", { class: "rn-title", children: i(e, "rnDetailsTitle") })
            ] }),
            /* @__PURE__ */ a("span", { class: "rn-summary-right", children: [
              b.envLocked && /* @__PURE__ */ a("span", { id: "rn-override-badge", class: "badge is-warn", children: i(e, "rnEnvLockedBadge") }),
              /* @__PURE__ */ a("span", { id: "rn-status-pill", class: ne, children: V })
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "rn-body", children: [
            /* @__PURE__ */ a("div", { class: "rn-row", children: [
              /* @__PURE__ */ a(
                "button",
                {
                  id: "rn-enable-btn",
                  type: "button",
                  class: `toggle-chip ${b.enabled ? "is-on" : ""}`,
                  "data-enabled": b.enabled ? "1" : "0",
                  "aria-pressed": b.enabled,
                  disabled: b.envLocked,
                  onClick: () => n.toggleRemoteNotifyEnabled(),
                  children: [
                    i(e, "rnEnableLabel"),
                    m,
                    i(e, b.enabled ? "stateOn" : "stateOff")
                  ]
                }
              ),
              /* @__PURE__ */ a("label", { class: "rn-inline-field", children: [
                /* @__PURE__ */ a("span", { class: "rn-field-label", children: i(e, "rnChannelLabel") }),
                /* @__PURE__ */ a(
                  "select",
                  {
                    id: "rn-channel-select",
                    class: "cutoff-select",
                    value: b.channel,
                    disabled: b.envLocked,
                    onChange: (_) => n.setRemoteNotifyChannel(
                      _.target.value
                    ),
                    children: [
                      /* @__PURE__ */ a("option", { value: "webhook", children: i(e, "rnChannelWebhook") }),
                      /* @__PURE__ */ a("option", { value: "telegram", children: i(e, "rnChannelTelegram") }),
                      /* @__PURE__ */ a("option", { value: "feishu", children: i(e, "rnChannelFeishu") }),
                      /* @__PURE__ */ a("option", { value: "dingtalk", children: i(e, "rnChannelDingtalk") }),
                      /* @__PURE__ */ a("option", { value: "bark", children: i(e, "rnChannelBark") }),
                      /* @__PURE__ */ a("option", { value: "ntfy", children: i(e, "rnChannelNtfy") })
                    ]
                  }
                )
              ] }),
              /* @__PURE__ */ a("label", { class: "rn-inline-field", children: [
                /* @__PURE__ */ a("span", { class: "rn-field-label", children: i(e, "rnCooldownLabel") }),
                /* @__PURE__ */ a(
                  "input",
                  {
                    id: "rn-cooldown-input",
                    type: "number",
                    min: 30,
                    max: 3600,
                    step: 10,
                    class: "cutoff-num-input rn-num-input",
                    value: String(b.cooldownSec),
                    disabled: b.envLocked,
                    onInput: (_) => n.setRemoteNotifyCooldown(Number(_.target.value || 300))
                  }
                )
              ] })
            ] }),
            K && /* @__PURE__ */ a("div", { id: "rn-url-row", class: "rn-field-block", children: [
              /* @__PURE__ */ a("div", { class: "rn-field-head", children: [
                /* @__PURE__ */ a("label", { for: "rn-url-input", id: "rn-url-label", class: "rn-field-label", children: i(e, F === "bark" || F === "ntfy" ? "rnUrlServerLabel" : "rnUrlLabel") }),
                /* @__PURE__ */ a("span", { class: "rn-field-head-right", children: [
                  b.urlHint && /* @__PURE__ */ a("span", { id: "rn-url-hint", class: "rn-saved-hint", children: b.urlHint }),
                  b.urlHint && !b.envLocked && /* @__PURE__ */ a(
                    "button",
                    {
                      id: "rn-url-clear-btn",
                      type: "button",
                      class: "btn btn-ghost btn-xs",
                      onClick: () => n.clearRemoteNotifyUrl(),
                      children: i(e, "rnClearBtn")
                    }
                  )
                ] })
              ] }),
              /* @__PURE__ */ a(
                "input",
                {
                  id: "rn-url-input",
                  type: "url",
                  autocomplete: "off",
                  spellcheck: !1,
                  class: "text-input rn-input",
                  placeholder: i(
                    e,
                    F === "bark" ? "rnUrlBarkPlaceholder" : F === "ntfy" ? "rnUrlNtfyPlaceholder" : "rnUrlPlaceholder"
                  ),
                  value: b.urlInput,
                  disabled: b.envLocked,
                  onInput: (_) => n.setRemoteNotifyField("urlInput", _.target.value)
                }
              )
            ] }),
            /* @__PURE__ */ a("div", { id: "rn-token-row", class: "rn-field-block", children: [
              /* @__PURE__ */ a("div", { class: "rn-field-head", children: [
                /* @__PURE__ */ a("label", { for: "rn-token-input", id: "rn-token-label", class: "rn-field-label", children: i(
                  e,
                  F === "telegram" ? "rnTokenBotLabel" : F === "bark" ? "rnTokenBarkLabel" : F === "ntfy" ? "rnTokenBearerLabel" : "rnTokenSecretLabel"
                ) }),
                /* @__PURE__ */ a("span", { class: "rn-field-head-right", children: [
                  b.hasToken && /* @__PURE__ */ a("span", { id: "rn-token-saved", class: "rn-saved-hint", children: i(e, "rnTokenSavedHint") }),
                  b.hasToken && !b.envLocked && /* @__PURE__ */ a(
                    "button",
                    {
                      id: "rn-token-clear-btn",
                      type: "button",
                      class: "btn btn-ghost btn-xs",
                      onClick: () => n.clearRemoteNotifyToken(),
                      children: i(e, "rnClearBtn")
                    }
                  )
                ] })
              ] }),
              /* @__PURE__ */ a(
                "input",
                {
                  id: "rn-token-input",
                  type: "password",
                  autocomplete: "off",
                  spellcheck: !1,
                  class: "text-input rn-input",
                  placeholder: i(e, "rnTokenPlaceholder"),
                  value: b.tokenInput,
                  disabled: b.envLocked,
                  onInput: (_) => n.setRemoteNotifyField("tokenInput", _.target.value)
                }
              )
            ] }),
            re && /* @__PURE__ */ a("div", { id: "rn-target-row", class: "rn-field-block", children: [
              /* @__PURE__ */ a("div", { class: "rn-field-head", children: [
                /* @__PURE__ */ a("label", { for: "rn-target-input", id: "rn-target-label", class: "rn-field-label", children: i(e, F === "ntfy" ? "rnTargetTopicLabel" : "rnTargetChatLabel") }),
                b.targetHint && /* @__PURE__ */ a("span", { id: "rn-target-hint", class: "rn-saved-hint", children: b.targetHint })
              ] }),
              /* @__PURE__ */ a(
                "input",
                {
                  id: "rn-target-input",
                  type: "text",
                  autocomplete: "off",
                  spellcheck: !1,
                  class: "text-input rn-input",
                  placeholder: i(
                    e,
                    F === "ntfy" ? "rnTargetTopicPlaceholder" : "rnTargetChatPlaceholder"
                  ),
                  value: b.targetInput,
                  disabled: b.envLocked,
                  onInput: (_) => n.setRemoteNotifyField("targetInput", _.target.value)
                }
              )
            ] }),
            /* @__PURE__ */ a("div", { class: "rn-field-block", children: [
              /* @__PURE__ */ a("span", { class: "rn-field-label", children: i(e, "rnEventsLabel") }),
              /* @__PURE__ */ a("div", { class: "chip-group", children: _t.map((_) => {
                const $ = b.events.includes(_);
                return /* @__PURE__ */ a(
                  "button",
                  {
                    id: `rn-ev-${_}`,
                    type: "button",
                    class: `toggle-chip ${$ ? "is-on" : ""}`,
                    "data-enabled": $ ? "1" : "0",
                    "aria-pressed": $,
                    disabled: b.envLocked,
                    onClick: () => n.toggleRemoteNotifyEvent(_),
                    children: [
                      /* @__PURE__ */ a("span", { class: "toggle-chip-dot", "aria-hidden": "true" }),
                      /* @__PURE__ */ a("span", { children: i(e, Ja[_]) })
                    ]
                  },
                  _
                );
              }) })
            ] }),
            /* @__PURE__ */ a("div", { class: "rn-actions-row", children: [
              /* @__PURE__ */ a(
                "button",
                {
                  id: "rn-save-btn",
                  type: "button",
                  class: "btn btn-primary btn-sm",
                  disabled: b.envLocked || b.saving,
                  onClick: () => void n.saveRemoteNotify(),
                  children: i(e, "rnSaveBtn")
                }
              ),
              /* @__PURE__ */ a(
                "button",
                {
                  id: "rn-test-btn",
                  type: "button",
                  class: "btn btn-sm",
                  disabled: b.testing,
                  onClick: () => void n.testRemoteNotify(),
                  children: i(e, b.testing ? "rnTestingBtn" : "rnTestBtn")
                }
              )
            ] }),
            b.statusMsg && /* @__PURE__ */ a(
              "div",
              {
                id: "rn-status-msg",
                class: `rn-status-msg ${b.statusKind === "ok" ? "is-ok" : b.statusKind === "err" ? "is-err" : ""}`,
                role: "status",
                children: b.statusMsg
              }
            ),
            /* @__PURE__ */ a("div", { class: "footnote", children: i(e, "rnPrivacyHint") })
          ] })
        ] })
      ]
    }
  );
}
const ei = [
  "kv-cache-card",
  "safety-audit-card",
  "watchdog-card",
  "savings-breakdown-card",
  "search-inspector-card",
  "exempt-accordion",
  "gates-health-accordion"
];
function ti({ store: t }) {
  const [n, e] = It(() => t.getState());
  return We(() => (e(t.getState()), t.subscribe(() => {
    e(t.getState());
  })), [t]), We(() => {
    const o = (l) => {
      l.key === "Escape" && (t.setAppearanceMenuOpen(!1), t.setUpdateSourceMenuOpen(!1), t.setKeepaliveMenuOpen(!1));
    }, s = (l) => {
      const p = l.target;
      p && (p.closest("#appearance-menu-fold") || t.setAppearanceMenuOpen(!1), p.closest("#update-source-fold") || t.setUpdateSourceMenuOpen(!1), p.closest("#kv-keepalive-group") || t.setKeepaliveMenuOpen(!1));
    };
    return document.addEventListener("keydown", o), document.addEventListener("click", s), () => {
      document.removeEventListener("keydown", o), document.removeEventListener("click", s);
    };
  }, [t]), We(() => {
    if (typeof IntersectionObserver > "u") return;
    const o = new IntersectionObserver(
      (s) => {
        for (const l of s)
          if (l.isIntersecting && l.target.id) {
            t.setActiveSection(l.target.id);
            break;
          }
      },
      { rootMargin: "-20% 0px -65% 0px", threshold: 0.01 }
    );
    for (const s of ei) {
      const l = document.getElementById(s);
      l && o.observe(l);
    }
    return () => o.disconnect();
  }, [t]), /* @__PURE__ */ a("div", { class: "shell", children: [
    /* @__PURE__ */ a(fa, { state: n, store: t }),
    /* @__PURE__ */ a(ja, { state: n, store: t }),
    /* @__PURE__ */ a("main", { class: "main-bands", children: [
      /* @__PURE__ */ a(ba, { state: n, store: t }),
      /* @__PURE__ */ a(Wa, { state: n, store: t }),
      /* @__PURE__ */ a(wa, { state: n, store: t }),
      /* @__PURE__ */ a(Xa, { state: n, store: t }),
      /* @__PURE__ */ a(Ca, { state: n }),
      /* @__PURE__ */ a(Sa, { state: n, store: t }),
      /* @__PURE__ */ a(ha, { state: n, store: t }),
      /* @__PURE__ */ a(ga, { state: n, store: t })
    ] })
  ] });
}
function ni(t) {
  const n = new Fn();
  window.apiFetch = n.raw.bind(n);
  const e = Ga({ api: n });
  return Zn(/* @__PURE__ */ a(ti, { store: e }), t), e.start(), e;
}
if (typeof document < "u") {
  const t = document.getElementById("app");
  t && ni(t);
}
export {
  ni as mountDashboard
};
