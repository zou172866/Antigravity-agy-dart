var st, D, Pn, he, zt, An, On, kt, ze, De, Rn, It, xt, Et, Xe = {}, et = [], la = /acit|ex(?:s|g|n|p|$)|rph|grid|ows|mnc|ntw|ine[ch]|zoo|^ord|itera/i, lt = Array.isArray;
function ue(t, n) {
  for (var e in n) t[e] = n[e];
  return t;
}
function Pt(t) {
  t && t.parentNode && t.parentNode.removeChild(t);
}
function ca(t, n, e) {
  var o, r, s, c = {};
  for (s in n) s == "key" ? o = n[s] : s == "ref" ? r = n[s] : c[s] = n[s];
  if (arguments.length > 2 && (c.children = arguments.length > 3 ? st.call(arguments, 2) : e), typeof t == "function" && t.defaultProps != null) for (s in t.defaultProps) c[s] === void 0 && (c[s] = t.defaultProps[s]);
  return Ve(t, c, o, r, null);
}
function Ve(t, n, e, o, r) {
  var s = { type: t, props: n, key: e, ref: o, __k: null, __: null, __b: 0, __e: null, __c: null, constructor: void 0, __v: r ?? ++Pn, __i: -1, __u: 0 };
  return r == null && D.vnode != null && D.vnode(s), s;
}
function me(t) {
  return t.children;
}
function je(t, n) {
  this.props = t, this.context = n;
}
function we(t, n) {
  if (n == null) return t.__ ? we(t.__, t.__i + 1) : null;
  for (var e; n < t.__k.length; n++) if ((e = t.__k[n]) != null && e.__e != null) return e.__e;
  return typeof t.type == "function" ? we(t) : null;
}
function da(t) {
  if (t.__P && t.__d) {
    var n = t.__v, e = n.__e, o = [], r = [], s = ue({}, n);
    s.__v = n.__v + 1, D.vnode && D.vnode(s), At(t.__P, s, n, t.__n, t.__P.namespaceURI, 32 & n.__u ? [e] : null, o, e ?? we(n), !!(32 & n.__u), r), s.__v = n.__v, s.__.__k[s.__i] = s, Kn(o, s, r), n.__e = n.__ = null, s.__e != e && Nn(s);
  }
}
function Nn(t) {
  if ((t = t.__) != null && t.__c != null) return t.__e = t.__c.base = null, t.__k.some(function(n) {
    if (n != null && n.__e != null) return t.__e = t.__c.base = n.__e;
  }), Nn(t);
}
function Vt(t) {
  (!t.__d && (t.__d = !0) && he.push(t) && !tt.__r++ || zt != D.debounceRendering) && ((zt = D.debounceRendering) || An)(tt);
}
function tt() {
  try {
    for (var t, n = 1; he.length; ) he.length > n && he.sort(On), t = he.shift(), n = he.length, da(t);
  } finally {
    he.length = tt.__r = 0;
  }
}
function Dn(t, n, e, o, r, s, c, u, f, l, m) {
  var y, d, g, k, T, h, x = o && o.__k || et, b = n.length;
  for (f = ua(e, n, x, f, b), y = 0; y < b; y++) (g = e.__k[y]) != null && (d = g.__i != -1 && x[g.__i] || Xe, g.__i = y, h = At(t, g, d, r, s, c, u, f, l, m), k = g.__e, g.ref && d.ref != g.ref && (d.ref && Ot(d.ref, null, g), m.push(g.ref, g.__c || k, g)), T == null && k != null && (T = k), 4 & g.__u ? (f = Hn(g, f, t), d.__e && (d.__e = null)) : typeof g.type == "function" && h !== void 0 ? f = h : k && (f = k.nextSibling), g.__u &= -7);
  return e.__e = T, f;
}
function ua(t, n, e, o, r) {
  var s, c, u, f, l, m = e.length, y = m, d = 0;
  for (t.__k = new Array(r), s = 0; s < r; s++) (c = n[s]) != null && typeof c != "boolean" && typeof c != "function" ? (typeof c == "string" || typeof c == "number" || typeof c == "bigint" || c.constructor == String ? c = t.__k[s] = Ve(null, c, null, null, null) : lt(c) ? c = t.__k[s] = Ve(me, { children: c }, null, null, null) : c.constructor === void 0 && c.__b > 0 ? c = t.__k[s] = Ve(c.type, c.props, c.key, c.ref ? c.ref : null, c.__v) : t.__k[s] = c, f = s + d, c.__ = t, c.__b = t.__b + 1, u = null, (l = c.__i = pa(c, e, f, y)) != -1 && (y--, (u = e[l]) && (u.__u |= 2)), u == null || u.__v == null ? (l == -1 && (r > m ? d-- : r < m && d++), typeof c.type != "function" && (c.__u |= 4)) : l != f && (l == f - 1 ? d-- : l == f + 1 ? d++ : (l > f ? d-- : d++, c.__u |= 4))) : t.__k[s] = null;
  if (y) for (s = 0; s < m; s++) (u = e[s]) != null && (2 & u.__u) == 0 && (u.__e == o && (o = we(u)), Un(u, u));
  return o;
}
function Hn(t, n, e) {
  var o, r;
  if (typeof t.type == "function") {
    for (o = t.__k, r = 0; o && r < o.length; r++) o[r] && (o[r].__ = t, n = Hn(o[r], n, e));
    return n;
  }
  t.__e != n && (n && t.type && !n.parentNode && (n = we(t)), n = e.insertBefore(t.__e, n || null));
  do
    n = n && n.nextSibling;
  while (n != null && n.nodeType == 8);
  return n;
}
function pa(t, n, e, o) {
  var r, s, c, u = t.key, f = t.type, l = n[e], m = l != null && (2 & l.__u) == 0;
  if (l === null && u == null || m && u == l.key && f == l.type) return e;
  if (o > (m ? 1 : 0)) {
    for (r = e - 1, s = e + 1; r >= 0 || s < n.length; ) if ((l = n[c = r >= 0 ? r-- : s++]) != null && (2 & l.__u) == 0 && u == l.key && f == l.type) return c;
  }
  return -1;
}
function jt(t, n, e) {
  n[0] == "-" ? t.setProperty(n, e ?? "") : t[n] = e == null ? "" : typeof e != "number" || la.test(n) ? e : e + "px";
}
function Ge(t, n, e, o, r) {
  var s, c;
  e: if (n == "style") if (typeof e == "string") t.style.cssText = e;
  else {
    if (typeof o == "string" && (t.style.cssText = o = ""), o) for (n in o) e && n in e || jt(t.style, n, "");
    if (e) for (n in e) o && e[n] == o[n] || jt(t.style, n, e[n]);
  }
  else if (n[0] == "o" && n[1] == "n") s = n != (n = n.replace(Rn, "$1")), c = n.toLowerCase(), n = c in t || n == "onFocusOut" || n == "onFocusIn" ? c.slice(2) : n.slice(2), t.l || (t.l = {}), t.l[n + s] = e, e ? o ? e[De] = o[De] : (e[De] = It, t.addEventListener(n, s ? Et : xt, s)) : t.removeEventListener(n, s ? Et : xt, s);
  else {
    if (r == "http://www.w3.org/2000/svg") n = n.replace(/xlink(H|:h)/, "h").replace(/sName$/, "s");
    else if (n != "width" && n != "height" && n != "href" && n != "list" && n != "form" && n != "tabIndex" && n != "download" && n != "rowSpan" && n != "colSpan" && n != "role" && n != "popover" && n in t) try {
      t[n] = e ?? "";
      break e;
    } catch {
    }
    typeof e == "function" || (e == null || e === !1 && n[4] != "-" ? t.removeAttribute(n) : t.setAttribute(n, n == "popover" && e == 1 ? "" : e));
  }
}
function Qt(t) {
  return function(n) {
    if (this.l) {
      var e = this.l[n.type + t];
      if (n[ze] == null) n[ze] = It++;
      else if (n[ze] < e[De]) return;
      return e(D.event ? D.event(n) : n);
    }
  };
}
function At(t, n, e, o, r, s, c, u, f, l) {
  var m, y, d, g, k, T, h, x, b, M, F, L, A, B, O, P, S = n.type;
  if (n.constructor !== void 0) return null;
  128 & e.__u && (f = !!(32 & e.__u), s = [u = n.__e = e.__e]), (m = D.__b) && m(n);
  e: if (typeof S == "function") {
    y = c.length;
    try {
      if (b = n.props, M = S.prototype && S.prototype.render, F = (m = S.contextType) && o[m.__c], L = m ? F ? F.props.value : m.__ : o, e.__c ? x = (d = n.__c = e.__c).__ = d.__E : (M ? n.__c = d = new S(b, L) : (n.__c = d = new je(b, L), d.constructor = S, d.render = ha), F && F.sub(d), d.state || (d.state = {}), d.__n = o, g = d.__d = !0, d.__h = [], d._sb = []), M && d.__s == null && (d.__s = d.state), M && S.getDerivedStateFromProps != null && (d.__s == d.state && (d.__s = ue({}, d.__s)), ue(d.__s, S.getDerivedStateFromProps(b, d.__s))), k = d.props, T = d.state, d.__v = n, g) M && S.getDerivedStateFromProps == null && d.componentWillMount != null && d.componentWillMount(), M && d.componentDidMount != null && d.__h.push(d.componentDidMount);
      else {
        if (M && S.getDerivedStateFromProps == null && b !== k && d.componentWillReceiveProps != null && d.componentWillReceiveProps(b, L), n.__v == e.__v || !d.__e && d.shouldComponentUpdate != null && d.shouldComponentUpdate(b, d.__s, L) === !1) {
          n.__v != e.__v && (d.props = b, d.state = d.__s, d.__d = !1), n.__e = e.__e, n.__k = e.__k, n.__k.some(function(_) {
            _ && (_.__ = n);
          }), et.push.apply(d.__h, d._sb), d._sb = [], d.__h.length && c.push(d), u = we(e);
          break e;
        }
        d.componentWillUpdate != null && d.componentWillUpdate(b, d.__s, L), M && d.componentDidUpdate != null && d.__h.push(function() {
          d.componentDidUpdate(k, T, h);
        });
      }
      if (d.context = L, d.props = b, d.__P = t, d.__e = !1, A = D.__r, B = 0, M) d.state = d.__s, d.__d = !1, A && A(n), m = d.render(d.props, d.state, d.context), et.push.apply(d.__h, d._sb), d._sb = [];
      else do
        d.__d = !1, A && A(n), m = d.render(d.props, d.state, d.context), d.state = d.__s;
      while (d.__d && ++B < 25);
      d.state = d.__s, d.getChildContext != null && (o = ue(ue({}, o), d.getChildContext())), M && !g && d.getSnapshotBeforeUpdate != null && (h = d.getSnapshotBeforeUpdate(k, T)), O = m != null && m.type === me && m.key == null ? qn(m.props.children) : m, u = Dn(t, lt(O) ? O : [O], n, e, o, r, s, c, u, f, l), d.base = n.__e, n.__u &= -161, d.__h.length && c.push(d), x && (d.__E = d.__ = null);
    } catch (_) {
      if (c.length = y, n.__v = null, f || s != null) {
        if (_.then) {
          for (n.__u |= f ? 160 : 128; u && u.nodeType == 8 && u.nextSibling; ) u = u.nextSibling;
          s != null && (s[s.indexOf(u)] = null), n.__e = u;
        } else if (s != null) for (P = s.length; P--; ) Pt(s[P]);
      } else n.__e = e.__e;
      n.__k == null && (n.__k = e.__k || []), _.then || $n(n), D.__e(_, n, e);
    }
  } else s == null && n.__v == e.__v ? (n.__k = e.__k, n.__e = e.__e) : u = n.__e = fa(e.__e, n, e, o, r, s, c, f, l);
  return (m = D.diffed) && m(n), 128 & n.__u ? void 0 : u;
}
function $n(t) {
  t && (t.__c && (t.__c.__e = !0), t.__k && t.__k.some($n));
}
function Kn(t, n, e) {
  for (var o = 0; o < e.length; o++) Ot(e[o], e[++o], e[++o]);
  D.__c && D.__c(n, t), t.some(function(r) {
    try {
      t = r.__h, r.__h = [], t.some(function(s) {
        s.call(r);
      });
    } catch (s) {
      D.__e(s, r.__v);
    }
  });
}
function qn(t) {
  return typeof t != "object" || t == null || t.__b > 0 ? t : lt(t) ? t.map(qn) : t.constructor !== void 0 ? null : ue({}, t);
}
function fa(t, n, e, o, r, s, c, u, f) {
  var l, m, y, d, g, k, T, h = e.props || Xe, x = n.props, b = n.type;
  if (b == "svg" ? r = "http://www.w3.org/2000/svg" : b == "math" ? r = "http://www.w3.org/1998/Math/MathML" : r || (r = "http://www.w3.org/1999/xhtml"), s != null) {
    for (l = 0; l < s.length; l++) if ((g = s[l]) && "setAttribute" in g == !!b && (b ? g.localName == b : g.nodeType == 3)) {
      t = g, s[l] = null;
      break;
    }
  }
  if (t == null) {
    if (b == null) return document.createTextNode(x);
    t = document.createElementNS(r, b, x.is && x), u && (D.__m && D.__m(n, s), u = !1), s = null;
  }
  if (b == null) h === x || u && t.data == x || (t.data = x);
  else {
    if (s = b == "textarea" && x.defaultValue != null ? null : s && st.call(t.childNodes), !u && s != null) for (h = {}, l = 0; l < t.attributes.length; l++) h[(g = t.attributes[l]).name] = g.value;
    for (l in h) g = h[l], l == "dangerouslySetInnerHTML" ? y = g : l == "children" || l in x || l == "value" && "defaultValue" in x || l == "checked" && "defaultChecked" in x || Ge(t, l, null, g, r);
    for (l in x) g = x[l], l == "children" ? d = g : l == "dangerouslySetInnerHTML" ? m = g : l == "value" ? k = g : l == "checked" ? T = g : u && typeof g != "function" || h[l] === g || Ge(t, l, g, h[l], r);
    if (m) u || y && (m.__html == y.__html || m.__html == t.innerHTML) || (t.innerHTML = m.__html), n.__k = [];
    else if (y && (t.innerHTML = ""), Dn(n.type == "template" ? t.content : t, lt(d) ? d : [d], n, e, o, b == "foreignObject" ? "http://www.w3.org/1999/xhtml" : r, s, c, s ? s[0] : e.__k && we(e, 0), u, f), s != null) for (l = s.length; l--; ) Pt(s[l]);
    u && b != "textarea" || (l = "value", b == "progress" && k == null ? t.removeAttribute("value") : k != null && (k !== t[l] || b == "progress" && !k || b == "option" && k != h[l]) && Ge(t, l, k, h[l], r), l = "checked", T != null && T != t[l] && Ge(t, l, T, h[l], r));
  }
  return t;
}
function Ot(t, n, e) {
  try {
    if (typeof t == "function") {
      var o = typeof t.__u == "function";
      o && t.__u(), o && n == null || (t.__u = t(n));
    } else t.current = n;
  } catch (r) {
    D.__e(r, e);
  }
}
function Un(t, n, e) {
  var o, r;
  if (D.unmount && D.unmount(t), (o = t.ref) && (o.current && o.current != t.__e || Ot(o, null, n)), (o = t.__c) != null) {
    if (o.componentWillUnmount) try {
      o.componentWillUnmount();
    } catch (s) {
      D.__e(s, n);
    }
    o.base = o.__P = o.__n = null;
  }
  if (o = t.__k) for (r = 0; r < o.length; r++) o[r] && Un(o[r], n, e || typeof t.type != "function");
  e || Pt(t.__e), t.__c = t.__ = t.__e = void 0;
}
function ha(t, n, e) {
  return this.constructor(t, e);
}
function ma(t, n, e) {
  var o, r, s, c;
  n == document && (n = document.documentElement), D.__ && D.__(t, n), r = (o = !1) ? null : n.__k, s = [], c = [], At(n, t = n.__k = ca(me, null, [t]), r || Xe, Xe, n.namespaceURI, r ? null : n.firstChild ? st.call(n.childNodes) : null, s, r ? r.__e : n.firstChild, o, c), Kn(s, t, c), t.props.children = null;
}
st = et.slice, D = { __e: function(t, n, e, o) {
  for (var r, s, c; n = n.__; ) if ((r = n.__c) && !r.__) try {
    if ((s = r.constructor) && s.getDerivedStateFromError != null && (r.setState(s.getDerivedStateFromError(t)), c = r.__d), r.componentDidCatch != null && (r.componentDidCatch(t, o || {}), c = r.__d), c) return r.__E = r;
  } catch (u) {
    t = u;
  }
  throw t;
} }, Pn = 0, je.prototype.setState = function(t, n) {
  var e;
  e = this.__s != null && this.__s != this.state ? this.__s : this.__s = ue({}, this.state), typeof t == "function" && (t = t(ue({}, e), this.props)), t && ue(e, t), t != null && this.__v && (n && this._sb.push(n), Vt(this));
}, je.prototype.forceUpdate = function(t) {
  this.__v && (this.__e = !0, t && this.__h.push(t), Vt(this));
}, je.prototype.render = me, he = [], An = typeof Promise == "function" ? Promise.prototype.then.bind(Promise.resolve()) : setTimeout, On = function(t, n) {
  return t.__v.__b - n.__v.__b;
}, tt.__r = 0, kt = Math.random().toString(8), ze = "__d" + kt, De = "__a" + kt, Rn = /(PointerCapture)$|Capture$/i, It = 0, xt = Qt(!1), Et = Qt(!0);
var ga = 0;
function a(t, n, e, o, r, s) {
  n || (n = {});
  var c, u, f = n;
  if ("ref" in f) for (u in f = {}, n) u == "ref" ? c = n[u] : f[u] = n[u];
  var l = { type: t, props: f, key: e, ref: c, __k: null, __: null, __b: 0, __e: null, __c: null, constructor: void 0, __v: --ga, __i: -1, __u: 0, __source: r, __self: s };
  if (typeof t == "function" && (c = t.defaultProps)) for (u in c) f[u] === void 0 && (f[u] = c[u]);
  return D.vnode && D.vnode(l), l;
}
class Yt extends Error {
  constructor(n, e, o, r) {
    super(o), this.name = "ApiClientError", this.status = n, this.path = e, this.body = r;
  }
}
class Gn {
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
    const o = new Headers(e.headers ?? {}), r = this.getSidecarToken(), s = this.getCsrfToken();
    r && !o.has("X-Sidecar-Token") && o.set("X-Sidecar-Token", r), s && !o.has("X-Agy-Dart-Token") && o.set("X-Agy-Dart-Token", s);
    const c = (e.method ?? "GET").toUpperCase();
    let u = e.body;
    c === "POST" && (o.has("Content-Type") || o.set("Content-Type", "application/json"), u === void 0 && (u = "{}"));
    const f = { ...e, method: c, headers: o };
    u !== void 0 && (f.body = u);
    const l = this.getSidecarFetch();
    return l ? l(n, f) : this.getFetchImpl()(n, f);
  }
  async request(n, e, o = {}) {
    const r = await this.raw(n, {
      ...o,
      method: "POST",
      body: JSON.stringify(e ?? {})
    }), s = await r.text();
    let c;
    if (s)
      try {
        c = JSON.parse(s);
      } catch {
        if (r.ok)
          throw new Yt(r.status, n, `Invalid JSON response for ${n}`, s);
        c = void 0;
      }
    if (!r.ok) {
      const u = c, f = u && typeof u.error == "string" && u.error || `HTTP ${r.status} for ${n}`;
      throw new Yt(r.status, n, f, c ?? s);
    }
    return c;
  }
  connectIslandStream(n, e = {}) {
    let o = !1, r = null, s = null, c = null, u = 1e3;
    const f = () => {
      if (r !== null && (clearTimeout(r), r = null), s !== null && (clearTimeout(s), s = null), c) {
        try {
          c.abort();
        } catch {
        }
        c = null;
      }
    }, l = () => {
      if (o) return;
      n.onTransportChange?.("polling");
      const g = async () => {
        if (!o)
          try {
            const k = await this.request("/api/island-state", e);
            o || n.onSnapshot(k);
          } catch (k) {
            o || n.onError?.(k);
          } finally {
            o || (r = setTimeout(() => {
              g();
            }, this.pollIntervalMs));
          }
      };
      g();
    }, m = () => {
      if (o) return;
      const g = u;
      u = Math.min(1e4, Math.round(u * 1.8)), s = setTimeout(() => {
        s = null, o || d();
      }, g);
    }, y = () => {
      const g = new URLSearchParams();
      e.conversationId && g.set("conversationId", e.conversationId), e.sessionId && g.set("sessionId", e.sessionId), e.scope && g.set("scope", e.scope), e.autoFollow !== void 0 && e.autoFollow !== null && g.set("autoFollow", String(e.autoFollow));
      const k = g.toString();
      return k ? `/api/island-stream?${k}` : "/api/island-stream";
    }, d = async () => {
      if (o) return;
      if (this.detectMode() === "sidecar-app") {
        l();
        return;
      }
      const g = typeof AbortController == "function" ? new AbortController() : null;
      c = g;
      try {
        const k = new Headers({ Accept: "text/event-stream" }), T = this.getCsrfToken(), h = this.getSidecarToken();
        T && k.set("X-Agy-Dart-Token", T), h && k.set("X-Sidecar-Token", h);
        const x = await this.getFetchImpl()(y(), {
          method: "GET",
          headers: k,
          signal: g?.signal
        });
        if (x.status === 404 || x.status === 405) {
          l();
          return;
        }
        if (!x.ok || !x.body || typeof x.body.getReader != "function") {
          m();
          return;
        }
        n.onTransportChange?.("sse"), u = 1e3;
        const b = x.body.getReader(), M = new TextDecoder();
        let F = "";
        for (; !o; ) {
          const { done: L, value: A } = await b.read();
          if (L) break;
          if (!A) continue;
          F += M.decode(A, { stream: !0 });
          const B = F.split(/\r?\n/);
          F = B.pop() ?? "";
          for (const O of B) {
            if (!O.startsWith("data:")) continue;
            const P = O.slice(5).trim();
            if (P)
              try {
                const S = JSON.parse(P);
                n.onSnapshot(S);
              } catch (S) {
                n.onError?.(S);
              }
          }
        }
        o || m();
      } catch (k) {
        o || (n.onError?.(k), m());
      } finally {
        c === g && (c = null);
      }
    };
    return d(), {
      stop: () => {
        o = !0, f();
      }
    };
  }
}
var He, $, bt, Zt, nt = 0, Wn = [], U = D, Jt = U.__b, Xt = U.__r, en = U.diffed, tn = U.__c, nn = U.unmount, an = U.__;
function Rt(t, n) {
  U.__h && U.__h($, t, nt || n), nt = 0;
  var e = $.__H || ($.__H = { __: [], __h: [] });
  return t >= e.__.length && e.__.push({}), e.__[t];
}
function Nt(t) {
  return nt = 1, va(Vn, t);
}
function va(t, n, e) {
  var o = Rt(He++, 2);
  if (o.t = t, !o.__c && (o.__ = [Vn(void 0, n), function(u) {
    var f = o.__N ? o.__N[0] : o.__[0], l = o.t(f, u);
    f !== l && (o.__N = [l, o.__[1]], o.__c.setState({}));
  }], o.__c = $, !$.__f)) {
    var r = function(u, f, l) {
      if (!o.__c.__H) return !0;
      var m = !1, y = o.__c.props !== u;
      if (o.__c.__H.__.some(function(g) {
        if (g.__N) {
          m = !0;
          var k = g.__[0];
          g.__ = g.__N, g.__N = void 0, k !== g.__[0] && (y = !0);
        }
      }), s) {
        var d = s.call(this, u, f, l);
        return m ? d || y : d;
      }
      return !m || y;
    };
    $.__f = !0;
    var s = $.shouldComponentUpdate, c = $.componentWillUpdate;
    $.componentWillUpdate = function(u, f, l) {
      if (this.__e) {
        var m = s;
        s = void 0, r(u, f, l), s = m;
      }
      c && c.call(this, u, f, l);
    }, $.shouldComponentUpdate = r;
  }
  return o.__N || o.__;
}
function Qe(t, n) {
  var e = Rt(He++, 3);
  !U.__s && zn(e.__H, n) && (e.__ = t, e.u = n, $.__H.__h.push(e));
}
function ya(t) {
  return nt = 5, ka(function() {
    return { current: t };
  }, []);
}
function ka(t, n) {
  var e = Rt(He++, 7);
  return zn(e.__H, n) && (e.__ = t(), e.__H = n, e.__h = t), e.__;
}
function ba() {
  for (var t; t = Wn.shift(); ) {
    var n = t.__H;
    if (t.__P && n) try {
      n.__h.some(Ye), n.__h.some(Bt), n.__h = [];
    } catch (e) {
      n.__h = [], U.__e(e, t.__v);
    }
  }
}
U.__b = function(t) {
  $ = null, Jt && Jt(t);
}, U.__ = function(t, n) {
  t && n.__k && n.__k.__m && (t.__m = n.__k.__m), an && an(t, n);
}, U.__r = function(t) {
  Xt && Xt(t), He = 0;
  var n = ($ = t.__c).__H;
  n && (bt === $ ? (n.__h = [], $.__h = [], n.__.some(function(e) {
    e.__N && (e.__ = e.__N), e.u = e.__N = void 0;
  })) : (n.__h.some(Ye), n.__h.some(Bt), n.__h = [], He = 0)), bt = $;
}, U.diffed = function(t) {
  en && en(t);
  var n = t.__c;
  n && n.__H && (n.__H.__h.length && (Wn.push(n) !== 1 && Zt === U.requestAnimationFrame || ((Zt = U.requestAnimationFrame) || wa)(ba)), n.__H.__.some(function(e) {
    e.u && (e.__H = e.u, e.u = void 0);
  })), bt = $ = null;
}, U.__c = function(t, n) {
  n.some(function(e) {
    try {
      e.__h.some(Ye), e.__h = e.__h.filter(function(o) {
        return !o.__ || Bt(o);
      });
    } catch (o) {
      n.some(function(r) {
        r.__h && (r.__h = []);
      }), n = [], U.__e(o, e.__v);
    }
  }), tn && tn(t, n);
}, U.unmount = function(t) {
  nn && nn(t);
  var n, e = t.__c;
  e && e.__H && (e.__H.__.some(function(o) {
    try {
      Ye(o);
    } catch (r) {
      n = r;
    }
  }), e.__H = void 0, n && U.__e(n, e.__v));
};
var on = typeof requestAnimationFrame == "function";
function wa(t) {
  var n, e = function() {
    clearTimeout(o), on && cancelAnimationFrame(n), setTimeout(t);
  }, o = setTimeout(e, 35);
  on && (n = requestAnimationFrame(e));
}
function Ye(t) {
  var n = $, e = t.__c;
  typeof e == "function" && (t.__c = void 0, e()), $ = n;
}
function Bt(t) {
  var n = $;
  t.__c = t.__(), $ = n;
}
function zn(t, n) {
  return !t || t.length !== n.length || n.some(function(e, o) {
    return e !== t[o];
  });
}
function Vn(t, n) {
  return typeof n == "function" ? n(t) : n;
}
const Ta = {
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
  partialRefreshError: "Partial refresh failed ({endpoints}): {err}",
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
  guidanceFailTwoRoundsFile: "{file} was edited twice and both checks failed. Inspect the latest error first.",
  guidanceFailTwoRounds: "This file was edited twice and both checks failed. Inspect the latest error first.",
  guidanceFailManyRoundsFile: "{file} failed checks across {n} edit rounds. Inspect the latest error first.",
  guidanceFailManyRounds: "This file failed checks across {n} edit rounds. Inspect the latest error first.",
  guidanceFailSingleCheck: "Latest check ({name}) failed. Inspect the latest error first.",
  guidanceFailUnresolvedCheck: "Unresolved failing check ({name}). Inspect its error first.",
  guidanceFailSingle: "Latest check failed. Inspect the latest error first.",
  guidanceFailMissingDetailsOne: "1 check failed, but error details are missing from the current log.",
  guidanceFailMissingDetailsMany: "{n} checks failed, but error details are missing from the current log.",
  guidanceFailPrevBatchMissingDetails: "An earlier check batch failed with missing details. Re-run that batch to confirm.",
  guidanceTimeout: "Check timed out — outcome is still unknown. You can re-run this check.",
  guidanceCritical: "This conversation is nearly full. Copy the Handoff Brief to capture where you are before compacting.",
  guidanceFreshWindow: "Repeated compactions or high retention detected — copy the Handoff Brief and continue in a fresh window.",
  guidancePurify: "High-reasoning context is getting heavy — copy /compact at the next milestone to purify context.",
  guidanceViewErrorBtn: "View Error",
  guidanceHideErrorBtn: "Hide Error",
  guidanceCopyHandoffBtn: "Copy Handoff Brief",
  errorBadgeLatest: "Latest error",
  errorBadgePrevious: "Previous real failure",
  errorViewerCloseTip: "Close error details",
  errorMetaExit: "exit {code}",
  errorMetaFile: "file: {file}",
  errorViewerMissingDetails: "(Current log is missing error details; check summary reported {n} failure(s))",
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
  netRoiTitle: "Net ROI",
  netRoiZeroTriggerTitle: "Zero-Trigger",
  netRoiZeroTriggerDesc: "{zero}/{tracked} sessions",
  netRoiStandingTaxTitle: "Standing Tax",
  netRoiStandingTaxDesc: "{rate} tok/window",
  netRoiHonestSavedTitle: "Honest Saved",
  netRoiHonestSavedDesc: "{active} active sessions",
  netRoiSingleTurnTitle: "Net (1-turn)",
  netRoiSingleTurnDesc: "rec: {rec}",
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
}, Ca = {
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
  partialRefreshError: "部分数据刷新失败（{endpoints}）：{err}",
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
  guidanceFailTwoRoundsFile: "这个文件（{file}）改了两轮，检查都没过。先看最近一次报错。",
  guidanceFailTwoRounds: "这个文件改了两轮，检查都没过。先看最近一次报错。",
  guidanceFailManyRoundsFile: "这个文件（{file}）改了 {n} 轮，检查都没过。先看最近一次报错。",
  guidanceFailManyRounds: "这个文件改了 {n} 轮，检查都没过。先看最近一次报错。",
  guidanceFailSingleCheck: "最近一次检查（{name}）没过。先看最近一次报错。",
  guidanceFailUnresolvedCheck: "还有检查未通过（{name}）。先看这项报错。",
  guidanceFailSingle: "最近一次检查没过。先看最近一次报错。",
  guidanceFailMissingDetailsOne: "有 1 项检查失败，当前日志缺少报错明细。",
  guidanceFailMissingDetailsMany: "有 {n} 项检查失败，当前日志缺少报错明细。",
  guidanceFailPrevBatchMissingDetails: "上批检查有失败，明细缺失。请重跑原检查批次确认。",
  guidanceTimeout: "检查超时，结果还不知道。可以重跑这项检查。",
  guidanceCritical: "这段对话快满了。先复制交接简报，记下做到哪儿，再压缩。",
  guidanceFreshWindow: "本会话已多次压缩或压后残留偏高，建议直接复制「交接简报」并换新窗口继续。",
  guidancePurify: "高推理模型上下文已过软阈值，建议阶段收尾后复制 /compact 提纯上下文。",
  guidanceViewErrorBtn: "看报错",
  guidanceHideErrorBtn: "收起报错",
  guidanceCopyHandoffBtn: "复制交接简报",
  errorBadgeLatest: "最近一次报错",
  errorBadgePrevious: "上一次真实报错",
  errorViewerCloseTip: "收起报错详情",
  errorMetaExit: "退出码 {code}",
  errorMetaFile: "文件：{file}",
  errorViewerMissingDetails: "（当前日志缺少报错明细；检查汇总显示有 {n} 项失败）",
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
  netRoiTitle: "净收益 (Net ROI)",
  netRoiZeroTriggerTitle: "零触发会话",
  netRoiZeroTriggerDesc: "{zero}/{tracked} 个会话",
  netRoiStandingTaxTitle: "常驻开销",
  netRoiStandingTaxDesc: "{rate} tok/窗口",
  netRoiHonestSavedTitle: "真实节省",
  netRoiHonestSavedDesc: "{active} 个活跃会话",
  netRoiSingleTurnTitle: "单轮净收益",
  netRoiSingleTurnDesc: "建议: {rec}",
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
}, jn = "agy-dart-ui-lang", wt = {
  en: Ta,
  zh: Ca
};
function rn(t) {
  const n = String(t ?? "").trim().toLowerCase();
  return n === "zh" || n === "en" ? n : null;
}
function Sa(t = {}) {
  try {
    const n = t.search ?? (typeof window < "u" ? window.location?.search ?? "" : ""), e = new URLSearchParams(n), o = rn(e.get("lang"));
    if (o) return o;
  } catch {
  }
  try {
    const n = t.storage !== void 0 ? t.storage : typeof localStorage < "u" ? localStorage : null;
    if (n) {
      const e = rn(n.getItem(jn));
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
function _a(t, n = typeof localStorage < "u" ? localStorage : null) {
  try {
    n?.setItem(jn, t);
  } catch {
  }
}
function xa(t, n) {
  if (!n) return t;
  let e = t;
  for (const [o, r] of Object.entries(n))
    e = e.split(`{${o}}`).join(String(r ?? ""));
  return e;
}
function i(t, n, e) {
  const r = (wt[t] ?? wt.en)[n] ?? wt.en[n] ?? n;
  return xa(r, e);
}
function Y(t) {
  const n = Number(t || 0);
  return !Number.isFinite(n) || n <= 0 ? "0 B" : n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${(n / 1024).toFixed(1)} KB` : `${(n / (1024 * 1024)).toFixed(2)} MB`;
}
function ee(t) {
  const n = Math.max(0, Math.round(Number(t || 0)));
  if (n < 60) return `${n}s`;
  const e = Math.floor(n / 60), o = n % 60;
  return o === 0 ? `${e}m` : `${e}m${o}s`;
}
function ne(t) {
  const n = Math.max(0, Math.round(Number(t || 0)));
  return n >= 1e3 ? `${Math.round(n / 1e3)}k` : String(n);
}
function Ea(t = typeof document < "u" ? document : null) {
  const n = t?.querySelector('meta[name="agy-dart-version"]')?.getAttribute("content")?.trim() ?? "";
  return !n || n === "__AGY_DART_VERSION__" ? "--" : n.startsWith("v") ? n : `v${n}`;
}
function Ba(t, n, e = Date.now()) {
  if (!t || t <= 0) return i(n, "quotaJustNow");
  const o = Math.max(0, Math.floor((e - t) / 1e3));
  if (o < 60) return i(n, "quotaJustNow");
  const r = Math.floor(o / 60);
  return r < 60 ? i(n, "quotaMinsAgo", { m: r }) : i(n, "quotaHoursAgo", { h: Math.floor(r / 60) });
}
function at(t, n, e, o = Date.now()) {
  if (!t || t <= 0)
    return n >= 100 ? i(e, "quotaFullShort") : "--";
  const r = t - o;
  if (r <= 0) return i(e, "quotaResetSoon");
  const s = Math.ceil(r / 6e4);
  if (s < 60) return `${s}m`;
  const c = Math.floor(s / 60), u = s % 60;
  if (c < 24) return u > 0 ? `${c}h${u}m` : `${c}h`;
  const f = Math.floor(c / 24), l = c % 24;
  return l > 0 ? `${f}d${l}h` : `${f}d`;
}
async function La(t, n = typeof document < "u" ? document : null) {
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
const sn = [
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
], Fa = /* @__PURE__ */ new Set([2048, 4096, 8192, 16384, 32768, 46080, 65536, 0]);
function Ma({ state: t, store: n }) {
  const { locale: e } = t, [o, r] = Nt(""), s = t.island?.windowTokens ?? t.cacheDiag?.modelProfile?.windowTokens ?? 2e5, c = Math.max(1, Math.round(s / 1e3)), u = Math.round(s * t.warmMinCtxPct / 100 / 1e3), f = t.warmMinCtxPct <= 0 ? i(e, "kaMinCtxNoMin") : `≈${u}k/${c}k`, l = t.scope === "lifetime" ? i(e, "cutoffLifetimeLabel") : t.scope === "app" ? i(e, "cutoffAppLabel") : i(e, "cutoffConvLabel"), m = t.scope === "app" ? i(e, "scopeApp") : t.scope === "lifetime" ? i(e, "scopeLifetime") : i(e, "scopeConv"), y = !Fa.has(t.cutoffBytes), d = async () => {
    await n.addCustomExemption(o) && r("");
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
              total: sn.length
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
                    onWheel: (g) => {
                      document.activeElement === g.currentTarget && g.currentTarget.blur();
                    },
                    onChange: (g) => n.setWarmMinCtxPct(Number(g.target.value || 0))
                  }
                ),
                /* @__PURE__ */ a("span", { class: "mono muted-note", children: "%" }),
                /* @__PURE__ */ a("span", { id: "ka-min-ctx-k-hint", class: "mono muted-note", children: f })
              ] }),
              /* @__PURE__ */ a("div", { class: "cutoff-control", children: [
                /* @__PURE__ */ a("span", { id: "cutoff-scope-label", children: l }),
                /* @__PURE__ */ a(
                  "select",
                  {
                    id: "cutoff-select",
                    class: "cutoff-select",
                    value: String(t.cutoffBytes),
                    onChange: (g) => void n.setCutoffBytes(Number(g.target.value || 0)),
                    children: [
                      /* @__PURE__ */ a("option", { value: "2048", children: "2 KB" }),
                      /* @__PURE__ */ a("option", { value: "4096", children: "4 KB" }),
                      /* @__PURE__ */ a("option", { value: "8192", children: "8 KB" }),
                      /* @__PURE__ */ a("option", { value: "16384", children: "16 KB" }),
                      /* @__PURE__ */ a("option", { value: "32768", children: "32 KB" }),
                      /* @__PURE__ */ a("option", { id: "cutoff-host-opt", value: "46080", children: i(e, "cutoffHostCap") }),
                      /* @__PURE__ */ a("option", { value: "65536", children: "64 KB" }),
                      /* @__PURE__ */ a("option", { id: "cutoff-none-opt", value: "0", children: i(e, "cutoffNone") }),
                      y && /* @__PURE__ */ a("option", { "data-custom-cutoff": "1", value: String(t.cutoffBytes), children: i(e, "cutoffCustomFmt", { size: Y(t.cutoffBytes) }) })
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
          /* @__PURE__ */ a("div", { id: "category-toggles", class: "chip-group", children: sn.map((g) => {
            const k = t.activeCategories.includes(g.id), T = i(e, g.labelKey), h = g.extensions.slice(0, 6).join(", ") + (g.extensions.length > 6 ? ", ..." : ""), x = i(e, "catTip", {
              name: T,
              count: g.extensions.length,
              sample: h,
              action: i(e, k ? "actionDisable" : "actionEnable")
            });
            return /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                "data-cat": g.id,
                class: `toggle-chip ${k ? "is-on" : ""}`,
                "aria-pressed": k,
                title: x,
                onClick: () => void n.toggleExemptCategory(g.id),
                children: [
                  /* @__PURE__ */ a("span", { class: "toggle-chip-dot", "aria-hidden": "true" }),
                  /* @__PURE__ */ a("span", { children: T })
                ]
              },
              g.id
            );
          }) }),
          /* @__PURE__ */ a("div", { class: "rn-field-block", children: [
            /* @__PURE__ */ a("div", { class: "rn-field-label", children: i(e, "customTypesLabel") }),
            /* @__PURE__ */ a("div", { id: "exempt-tags", class: "chip-group", children: t.customExtensions.length === 0 ? /* @__PURE__ */ a("span", { class: "muted-note", children: i(e, "noCustomExt") }) : t.customExtensions.map((g) => /* @__PURE__ */ a("span", { class: "ext-chip", children: [
              /* @__PURE__ */ a("span", { children: g }),
              /* @__PURE__ */ a(
                "button",
                {
                  type: "button",
                  "data-ext": g,
                  class: "ext-remove",
                  title: i(e, "removeCustomTip"),
                  onClick: () => void n.removeCustomExemption(g),
                  children: "×"
                }
              )
            ] }, g)) }),
            /* @__PURE__ */ a("div", { class: "input-row", children: [
              /* @__PURE__ */ a(
                "input",
                {
                  id: "new-exempt-input",
                  type: "text",
                  class: "text-input",
                  placeholder: i(e, "customExtPlaceholder"),
                  value: o,
                  onInput: (g) => r(g.target.value),
                  onKeyDown: (g) => {
                    g.key === "Enter" && !g.isComposing && d();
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
            /* @__PURE__ */ a("strong", { id: "exempt-scope-note", children: m }),
            " ",
            i(e, "exemptScopeExplainSuffix")
          ] })
        ] })
      ]
    }
  );
}
function Ae(t) {
  if (t == null || typeof t == "boolean") return NaN;
  if (typeof t == "string" && t.trim() === "") return NaN;
  const n = Number(t);
  return Number.isFinite(n) ? n : NaN;
}
function Ia(t, n, e) {
  const o = !!t?.hasUsage, r = Ae(t?.contextPct), s = Ae(t?.contextTokens), c = Ae(t?.windowTokens), u = Ae(n?.modelProfile?.windowTokens), f = Number.isFinite(c) && c > 0 ? c : Number.isFinite(u) && u > 0 ? u : 2e5, l = Number.isFinite(s) && s >= 0 && f > 0 ? s / f * 100 : NaN, m = Number.isFinite(r) ? r : l, y = !!(o && Number.isFinite(m)), d = y ? Math.max(0, Math.min(100, m)) : 0, g = Math.round(d), k = (t?.watermark ?? "ok").toLowerCase(), T = k === "critical" || d >= 85 ? "critical" : k === "warn" || k === "high" || d >= 65 ? "warn" : "ok", h = !!t?.isBusy, b = o && (!Number.isFinite(s) || s >= 4e3) ? Ae(t?.ttlRemainingSec) : NaN, M = h ? i(e, "islandCapsuleBusy") : Number.isFinite(b) && b === 0 ? i(e, "islandCapsuleExpired") : Number.isFinite(b) && b > 0 ? ee(b) : i(e, "islandCapsuleReady");
  return { hasPct: y, clampedPct: d, displayPct: g, level: T, busy: h, ttlLabel: M };
}
function Pa({ state: t, store: n }) {
  if (!t.isFramelessIsland)
    return null;
  const { locale: e } = t, o = t.island, { hasPct: r, clampedPct: s, displayPct: c, level: u, busy: f, ttlLabel: l } = Ia(
    o,
    t.cacheDiag,
    e
  ), m = o?.activeConversationTitle?.trim() || "agy-dart";
  return /* @__PURE__ */ a(me, { children: [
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
        onMouseDown: (y) => {
          y.button === 0 && y.target?.id === "island-capsule-dot" && n.handleFramelessDragMouseDown(y.detail);
        },
        onKeyDown: (y) => {
          (y.key === "Enter" || y.key === " ") && (y.preventDefault(), n.expandFramelessIsland({ lock: !0 }));
        },
        children: [
          /* @__PURE__ */ a(
            "span",
            {
              id: "island-capsule-dot",
              class: `island-capsule-dot ${f ? "is-busy" : ""}`,
              "data-level": u,
              "aria-hidden": "true"
            }
          ),
          /* @__PURE__ */ a("span", { id: "island-capsule-pct", class: "island-capsule-pct mono", children: r ? `${c}%` : "--%" }),
          /* @__PURE__ */ a("span", { class: "island-capsule-track", "aria-hidden": "true", children: /* @__PURE__ */ a(
            "span",
            {
              id: "island-capsule-fill",
              class: "island-capsule-fill",
              "data-level": u,
              style: { width: `${s.toFixed(1)}%` }
            }
          ) }),
          /* @__PURE__ */ a("span", { id: "island-capsule-ttl", class: "island-capsule-ttl mono", children: l })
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
          onMouseDown: (y) => {
            y.button === 0 && n.handleFramelessDragMouseDown(y.detail);
          },
          onDblClick: () => n.toggleFramelessLock(),
          children: [
            /* @__PURE__ */ a(
              "span",
              {
                id: "island-strip-dot",
                class: `island-capsule-dot ${f ? "is-busy" : ""}`,
                "data-level": u,
                "aria-hidden": "true"
              }
            ),
            /* @__PURE__ */ a("span", { id: "island-frameless-title", class: "island-frameless-title", title: m, children: m })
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
function Aa(t) {
  return t <= 0 ? 0 : Math.min(800, Math.max(50, Math.round(t / 40)));
}
function Oa({ state: t, store: n }) {
  const { locale: e } = t, o = !!t.doctor?.ok && t.doctor?.doctor?.integrity === "ok", r = e === "zh" ? "：" : ": ", s = t.doctor?.doctor?.health, c = (s?.dbSizeBytes ?? 0) + (s?.walSizeBytes ?? 0), u = Number(s?.reclaimableBytes ?? 0), f = Number(s?.reclaimablePct ?? 0), l = u > 0 && (u >= 65536 || f >= 10), m = t.stats?.stats?.breakdown, y = m?.cliFilters ?? 0, d = m?.dedups ?? 0, g = t.cutoffBytes === 0 ? i(e, "gateReadDisabled") : i(e, "gateReadEnabled", {
    size: Y(t.cutoffBytes),
    lines: Aa(t.cutoffBytes),
    noise: "16 KB",
    review: "128 KB"
  }), k = t.maintenanceStatus === "running" ? i(e, "vacuumingBtn") : t.maintenanceStatus === "deferred" ? i(e, "vacuumDeferredBtn") : t.maintenanceStatus === "ok" ? t.maintenanceReclaimedBytes > 0 ? i(e, "vacuumFreedBtn", { size: Y(t.maintenanceReclaimedBytes) }) : i(e, "vacuumOkBtn") : i(e, "vacuumBtn");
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
                    r,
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
                    r,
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
                /* @__PURE__ */ a("span", { id: "gate-read-cutoff", children: g })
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
                    class: `btn btn-ghost btn-sm ${l ? "" : "hidden"}`,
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
                    children: k
                  }
                )
              ] })
            ] }),
            /* @__PURE__ */ a("div", { class: "metrics-grid", children: [
              /* @__PURE__ */ a("div", { class: "metric-tile", title: i(e, "healthStorageTip"), children: [
                /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(e, "healthStorage") }),
                /* @__PURE__ */ a("span", { id: "db-size-label", class: "metric-tile-val tabular", children: c > 0 ? Y(c) : "SQLite (WAL)" }),
                l && /* @__PURE__ */ a("span", { id: "db-reclaimable-sub", class: "metric-tile-desc tabular", children: i(e, "storageReclaimableFmt", {
                  size: Y(u),
                  pct: Math.round(f)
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
                  y,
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
const ln = /^(?:check|checks|verify|run_checks)$/i, Ra = /\s+\(\d+(?:\.\d+)?\s*(?:ms|s)\)$/i, Na = /(?:Verify \[TIMEOUT\b|\(timed out\)|## \[TIMEOUT\b)/i, Da = /^\s*(?:TIMED OUT|Command timed out\b)/i, Ha = /\b(?:AssertionError|TypeError|ReferenceError|SyntaxError|error\s+TS\d+|FAIL\b)/i, $a = /^Checks:\s*\d+\/\d+\s+passed,\s*(\d+)\s+failed/i;
function Oe(t) {
  return !!(t && t !== "default" && t !== "all" && t !== "app");
}
function Dt(t) {
  return typeof t == "number" && Number.isFinite(t) ? t : null;
}
function Qn(t) {
  if (!t) return 0;
  const n = Date.parse(t);
  return Number.isFinite(n) ? n : 0;
}
function Ka(t) {
  return t.scope !== "conversation" ? !1 : !t.autoFollow && Oe(t.lockedConversationId) ? !0 : Oe(t.island?.activeConversationId) || Oe(t.stats?.sessionId) || Oe(t.cacheDiag?.sessionId) || Oe(t.resume?.sessionId);
}
function it(t) {
  const n = String(t ?? "").replace(/\s+/g, " ").trim();
  return n ? n.replace(Ra, "").trim() : "";
}
function qa(t, n) {
  if (!t) return "";
  if (Array.isArray(t.batchNames) && t.batchNames.length > 1) {
    const o = t.batchNames.map((r) => it(r)).filter((r) => r && !ln.test(r));
    if (o.length > 0) {
      const r = n === "zh" ? "、" : ", ", s = o.slice(0, 3).join(r), c = o.length > 3 ? `${s} +${o.length - 3}` : s;
      return c.length > 64 ? `${c.slice(0, 61)}...` : c;
    }
  }
  const e = it(t.name || t.command || "");
  return !e || ln.test(e) ? "" : e.length > 64 ? `${e.slice(0, 61)}...` : e;
}
function Tt(t) {
  const n = t.outcome === "pass" || t.outcome === "timeout" ? t.outcome : "fail", e = !!t.missingDetails, o = Array.isArray(t.files) ? t.files.filter((s) => !!s) : [], r = Array.isArray(t.batchNames) && t.batchNames.length > 0 ? t.batchNames.slice(0, 4) : void 0;
  return {
    outcome: n,
    kind: t.kind || "test",
    checkKey: t.checkKey || "",
    name: t.name || t.command || (t.kind === "build" ? "build" : "test"),
    command: t.command || "",
    ...r ? { batchNames: r } : {},
    exitCode: Dt(t.exitCode),
    firstErrorLine: t.firstErrorLine || "",
    errorExcerpt: t.errorExcerpt || "",
    missingDetails: e,
    missingFailureCount: e ? Math.max(1, Number(t.missingFailureCount || 1)) : 0,
    summaryHeader: t.summaryHeader || "",
    files: o,
    at: t.at || null
  };
}
function cn(t, n) {
  const e = n.kind || t || "test", o = String(n.summary ?? ""), r = String(n.failureExcerpt ?? ""), s = !!n.missingDetails, c = n.command || "", u = s && !c ? o || "run_checks" : it(n.name || "") || c || (e === "build" ? "build" : "test");
  return {
    outcome: "fail",
    kind: e,
    checkKey: n.checkKey || "",
    name: u,
    command: c,
    exitCode: s ? null : Dt(n.exitCode),
    firstErrorLine: n.firstErrorLine || "",
    errorExcerpt: r || (s ? "" : o),
    missingDetails: s,
    missingFailureCount: s ? Math.max(1, Number(n.missingFailureCount || 1)) : 0,
    summaryHeader: o,
    files: [],
    at: n.at || null,
    _ts: Qn(n.at)
  };
}
function Ua(t) {
  const n = t?.sessionCheckpoint;
  if (!n) return null;
  const e = [], o = [], r = (f, l) => {
    if (!l) return;
    const m = String(l.summary ?? ""), y = String(l.failureExcerpt ?? ""), d = l.outcome === "timeout" || l.timedOut === !0, g = !l.ok && !l.outcome && (Na.test(m) || Da.test(y) && !Ha.test(y)), k = d || g, T = l.ok ? "pass" : k ? "timeout" : "fail";
    let h = !!l.missingDetails, x = Math.max(0, Number(l.missingFailureCount || 0));
    if (T === "fail" && !y && !h) {
      const L = m.match($a), A = L?.[1] ? Number(L[1]) : 0;
      A > 0 && (h = !0, x = A);
    }
    const b = l.command || "", M = Array.isArray(l.batchNames) && l.batchNames.length > 0 ? l.batchNames.slice(0, 4) : void 0, F = T === "timeout" ? l.exitCode === 124 ? 124 : null : Dt(l.exitCode) ?? (l.ok ? 0 : null);
    if (e.push({
      outcome: T,
      kind: f,
      checkKey: l.checkKey || "",
      name: h && !b ? m || "run_checks" : b || f,
      command: b,
      ...M ? { batchNames: M } : {},
      exitCode: F,
      firstErrorLine: T === "fail" && l.firstErrorLine || "",
      errorExcerpt: T === "fail" ? y || (h ? "" : m) : "",
      missingDetails: T === "fail" ? h : !1,
      missingFailureCount: T === "fail" && h ? Math.max(1, x || 1) : 0,
      summaryHeader: m,
      files: [],
      at: l.at || null,
      _ts: Qn(l.at)
    }), Array.isArray(l.unresolvedFailures) && l.unresolvedFailures.length > 0)
      for (const L of l.unresolvedFailures)
        L && o.push(cn(f, L));
    else T === "timeout" && l.previousFailure && o.push(cn(f, l.previousFailure));
  };
  if (r("test", n.lastTest), r("build", n.lastBuild), e.length === 0) return null;
  e.sort((f, l) => l._ts - f._ts);
  const s = [...o, ...e.filter((f) => f.outcome === "fail")].sort(
    (f, l) => l._ts - f._ts
  ), c = /* @__PURE__ */ new Set(), u = [];
  for (const f of s) {
    const l = f.checkKey || `${f.kind}:${f.command || f.name}:${f.missingDetails ? "m" : "r"}`;
    c.has(l) || (c.add(l), u.push(dn(f)));
  }
  return {
    latestCheck: dn(e[0]),
    latestRealFailure: u[0] ?? null,
    unresolvedFailures: u,
    hasConfirmedResult: !0
  };
}
function dn(t) {
  const { _ts: n, ...e } = t;
  return e;
}
function Ga(t, n) {
  if (!t.checkKey || !t.command || t.missingDetails || t.errorExcerpt || t.firstErrorLine)
    return t;
  const e = n.unresolvedFailures.find(
    (o) => !o.missingDetails && o.checkKey === t.checkKey && o.command === t.command && o.exitCode === t.exitCode && (!o.at || !t.at || Date.parse(o.at) >= Date.parse(t.at))
  );
  return e?.errorExcerpt ? {
    ...t,
    errorExcerpt: e.errorExcerpt,
    firstErrorLine: e.firstErrorLine
  } : t;
}
function Wa(t) {
  const { kv: n = null, resume: e = null, locale: o } = t, r = t.scope ?? "conversation", s = !!(n && n.transcriptFound && n.turnsWithUsage), c = r === "conversation", u = !!t.isConfirmed;
  let f = c && n?.checkStatus ? {
    latestCheck: n.checkStatus.latestCheck ? Tt(n.checkStatus.latestCheck) : null,
    latestRealFailure: n.checkStatus.latestRealFailure ? Tt(n.checkStatus.latestRealFailure) : null,
    unresolvedFailures: Array.isArray(n.checkStatus.unresolvedFailures) ? n.checkStatus.unresolvedFailures.filter((b) => !!b).map(Tt) : [],
    hasConfirmedResult: !!n.checkStatus.hasConfirmedResult
  } : null;
  const l = c && u ? Ua(e) : null;
  (!f || !f.hasConfirmedResult) && l && (f = l);
  const m = f?.latestCheck ?? null;
  let y = f?.unresolvedFailures ?? [];
  n?.transcriptSampling?.isTailSampled && l && y.length === 0 && !f?.latestRealFailure && m?.outcome !== "fail" && (y = l.unresolvedFailures);
  let d = f?.latestRealFailure ?? y[0] ?? null;
  l && f !== l && d && (d = Ga(d, l));
  const g = n?.loopWatch ?? null, k = Number(g?.editFailOscillations ?? 0), T = Array.isArray(g?.oscillatingFiles) && g.oscillatingFiles[0] || Array.isArray(d?.files) && d.files[0] || "";
  if (!!(s && n?.watermark === "critical")) {
    const b = d ?? (m?.outcome === "fail" ? m : null), M = n?.compactAdvice === "handoff_fresh_window";
    return {
      kind: M ? "fresh_window" : "critical",
      tone: "is-danger",
      text: i(o, M ? "guidanceFreshWindow" : "guidanceCritical"),
      showHandoffBtn: !0,
      errorDetail: b,
      errorIsPrevious: !!(b && m?.outcome === "timeout")
    };
  }
  if (m?.outcome === "timeout")
    return {
      kind: "timeout",
      tone: "is-warn",
      text: i(o, "guidanceTimeout"),
      showHandoffBtn: !1,
      errorDetail: d,
      errorIsPrevious: !0
    };
  if (k >= 2 || m?.outcome === "fail" || y.length > 0) {
    const b = d ?? (m?.outcome === "fail" ? m : null) ?? {
      outcome: "fail",
      kind: "test",
      checkKey: "",
      name: T || "check",
      command: "",
      exitCode: null,
      firstErrorLine: "",
      errorExcerpt: "",
      missingDetails: !1,
      missingFailureCount: 0,
      summaryHeader: "",
      files: T ? [T] : [],
      at: null
    }, M = !!(b.missingDetails && !b.errorExcerpt && !b.firstErrorLine);
    let F;
    if (M) {
      const L = Math.max(1, b.missingFailureCount || y.length || 1);
      m?.outcome === "pass" ? F = i(o, "guidanceFailPrevBatchMissingDetails") : F = L === 1 ? i(o, "guidanceFailMissingDetailsOne") : i(o, "guidanceFailMissingDetailsMany", { n: L });
    } else if (k >= 2)
      k === 2 ? F = T ? i(o, "guidanceFailTwoRoundsFile", { file: T }) : i(o, "guidanceFailTwoRounds") : F = T ? i(o, "guidanceFailManyRoundsFile", { file: T, n: k }) : i(o, "guidanceFailManyRounds", { n: k });
    else {
      const L = it(d?.name || m?.name || "");
      m?.outcome === "pass" && L ? F = i(o, "guidanceFailUnresolvedCheck", { name: L }) : F = L ? i(o, "guidanceFailSingleCheck", { name: L }) : i(o, "guidanceFailSingle");
    }
    return {
      kind: "fail",
      tone: "is-danger",
      text: F,
      showHandoffBtn: !1,
      errorDetail: b,
      errorIsPrevious: !1
    };
  }
  if (s && (n?.watermark === "warn" || n?.watermark === "ok")) {
    if (n.compactAdvice === "handoff_fresh_window")
      return {
        kind: "fresh_window",
        tone: "is-danger",
        text: i(o, "guidanceFreshWindow"),
        showHandoffBtn: !0,
        errorDetail: null,
        errorIsPrevious: !1
      };
    if (n.compactAdvice === "high_reasoning_purify")
      return {
        kind: "purify",
        tone: "is-warn",
        text: i(o, "guidancePurify"),
        showHandoffBtn: !0,
        errorDetail: null,
        errorIsPrevious: !1
      };
  }
  if (m?.outcome === "pass") {
    const b = qa(m, o);
    return {
      kind: "pass",
      tone: "is-ok",
      text: b ? i(o, "guidancePassNamed", { name: b }) : i(o, "guidancePass"),
      showHandoffBtn: !1,
      errorDetail: null,
      errorIsPrevious: !1
    };
  }
  return {
    kind: "none",
    tone: "is-neutral",
    text: i(o, "guidanceNoCheck"),
    showHandoffBtn: !1,
    errorDetail: null,
    errorIsPrevious: !1
  };
}
function za() {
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
function Ht() {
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
function Va() {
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
function ja() {
  return /* @__PURE__ */ a("svg", { width: "12", height: "12", viewBox: "0 0 16 16", fill: "none", "aria-hidden": "true", children: [
    /* @__PURE__ */ a("rect", { x: "2", y: "3", width: "12", height: "10", rx: "2", stroke: "currentColor", "stroke-width": "1.3" }),
    /* @__PURE__ */ a("path", { d: "M2 6h12", stroke: "currentColor", "stroke-width": "1.3" })
  ] });
}
function un() {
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
function pn({ palette: t, className: n = "appearance-palette-icon" }) {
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
const fn = [
  { key: "thinking", label: "Thinking" },
  { key: "file_reads", label: "Files" },
  { key: "tool_results", label: "Tools" },
  { key: "assistant", label: "Assistant" },
  { key: "user", label: "User" },
  { key: "tool_calls", label: "Calls" },
  { key: "media", label: "Media" }
];
function Qa({ state: t, store: n }) {
  const { locale: e } = t, o = t.cacheDiag, r = o, s = t.island, c = t.stats?.stats, u = s?.contextTokens ?? 0, f = s?.windowTokens ?? o?.modelProfile?.windowTokens ?? 2e5, l = typeof s?.contextPct == "number" ? s.contextPct : f > 0 ? u / f * 100 : 0, m = Math.max(0, Math.min(100, Math.round(l))), y = Math.max(m, Math.min(100, Math.round(r?.estimatedGhostPct ?? m))), d = s?.watermark ?? o?.watermark ?? "ok", g = d === "critical", k = d === "warn" || d === "high", T = g ? "is-critical" : k ? "is-warn" : "", h = Math.round(f * 0.7 / 1e3), x = Math.round(f * 0.9 / 1e3), b = g ? i(e, "wmCritical", { k: x }) : k ? i(e, "wmHigh", { k: h }) : i(e, "wmOk"), M = s?.ttlMaxSec ?? o?.cacheTtlSec ?? 300, F = s?.ttlRemainingSec ?? o?.estimatedTtlSec ?? 0, L = !!s?.isBusy, A = F > M * 0.4 ? "hot" : F > 0 ? "warm" : "cold", B = M > 0 ? Math.max(0, Math.min(100, Math.round(F / M * 100))) : 0, O = r?.idleSec ?? 0, P = L ? i(e, "ttlActiveBadge") : F > 0 ? i(e, "ttlLeftBadge", { rem: ee(F) }) : O > 0 ? i(e, "ttlExpiredBadge", { idle: ee(O) }) : i(e, "ttlColdBadge"), S = L ? i(e, "ttlActiveBar") : F > 0 ? F < 60 ? i(e, "ttlExpiringBar", { rem: ee(F), total: ee(M) }) : i(e, "ttlWarmBar", { rem: ee(F), total: ee(M) }) : O > 0 ? i(e, "ttlExpiredBar", { total: ee(M), idle: ee(O) }) : `0s / ${ee(M)}`, _ = c?.tokensKeptOut ?? 0, K = Math.round(c?.savingsPercent ?? 0), re = c?.keptOutBytes ?? 0, G = typeof r?.cacheHitRatePct == "number" ? `${Math.round(r.cacheHitRatePct)}%` : "--", Q = r?.bustCount ?? 0, ae = r?.rePrefillWasteTokens ? ne(r.rePrefillWasteTokens) : "0", E = t.quota && "quota" in t.quota ? t.quota.quota : t.island?.quota, q = E?.gemini ?? E?.thirdParty ?? null, w = typeof q?.fiveHour?.remainingPct == "number" ? Math.max(0, Math.min(100, Math.round(q.fiveHour.remainingPct))) : null, ie = typeof q?.weekly?.remainingPct == "number" ? Math.max(0, Math.min(100, Math.round(q.weekly.remainingPct))) : null, Te = q?.fiveHour?.resetAtMs ?? 0, Ce = q?.weekly?.resetAtMs ?? 0, xe = w !== null || ie !== null, W = (R) => R === null ? "ok" : R <= 15 ? "critical" : R <= 35 ? "warn" : "ok", Ee = t.popoutQuickBusyKind ? i(e, "popoutHandoffBusy") : t.popoutQuickCopyStatus === "error" ? i(e, "copyFailedBtn") : t.popoutQuickCopyStatus === "prompt" ? i(e, "handoffPromptCopiedBtn") : t.popoutQuickCopyStatus === "compact" ? i(e, "handoffCompactCopiedBtn") : t.popoutQuickCopyStatus === "brief" ? i(e, "copiedBtn") : !t.island?.activeConversationId && !t.lockedConversationId ? i(e, "popoutHandoffNoTarget") : "", te = m > 0 ? i(e, "ctxSynthActive", {
    pct: m,
    tok: ne(_),
    rate: `${K}%`
  }) : i(e, "ctxSynthIdle", {
    tok: ne(_),
    rate: `${K}%`
  }), pe = Wa({
    kv: o,
    resume: t.resume,
    scope: t.scope,
    isConfirmed: Ka(t),
    locale: e
  }), N = pe.errorDetail, Se = N && typeof N.exitCode == "number" && Number.isFinite(N.exitCode) ? N.exitCode : null, dt = N ? N.errorExcerpt.trim() || N.firstErrorLine.trim() || (N.missingDetails ? "" : N.summaryHeader.trim()) || (N.missingDetails ? i(e, "errorViewerMissingDetails", {
    n: Math.max(1, N.missingFailureCount || 1)
  }) : Se !== null ? i(e, "errorViewerNoExcerpt", { code: Se }) : i(e, "errorViewerNoExcerptNoCode")) : "", _e = r?.recentTurns ?? [], Be = r?.compositionBreakdown ?? {}, Ke = Object.values(Be).reduce(
    (R, j) => R + Number(j || 0),
    0
  ), qe = A === "cold" ? i(e, "handoffWarmthCold") : A === "hot" || A === "warm" ? i(e, "handoffWarmthWarm") : i(e, "handoffWarmthDefault"), Le = t.handoffCopyStatus === "brief" ? i(e, "copiedBtn") : t.handoffCopyStatus === "error" ? i(e, "copyFailedBtn") : i(e, "copyBriefBtn"), ut = t.handoffCopyStatus === "prompt" ? i(e, "handoffPromptCopiedBtn") : i(e, "copyPromptBtn"), J = t.handoffCopyStatus === "compact" ? i(e, "handoffCompactCopiedBtn") : i(e, "copyCompactBtn");
  return /* @__PURE__ */ a(
    "section",
    {
      id: "kv-cache-card",
      "data-band": "ctx",
      class: `card ${T}`,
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
                  onChange: (R) => void n.setGlobalKeepalive(Number(R.target.value || 0)),
                  children: [
                    !t.globalKeepaliveHydrated && /* @__PURE__ */ a("option", { value: "", children: "--" }),
                    (t.globalKeepaliveHydrated && ![0, 1, 3, 5, 10, 20].includes(t.globalKeepaliveMax) ? [0, 1, 3, 5, 10, 20, t.globalKeepaliveMax].sort((R, j) => R - j) : [0, 1, 3, 5, 10, 20]).map((R) => /* @__PURE__ */ a("option", { value: String(R), children: R === 0 ? i(e, "stateOff") : `${R}×` }, R))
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
                  /* @__PURE__ */ a(za, {}),
                  /* @__PURE__ */ a("span", { children: i(e, "handoffBrief") })
                ]
              }
            )
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: `kv-spotlight ${T}`, children: [
          /* @__PURE__ */ a("div", { class: "kv-spotlight-top", children: [
            /* @__PURE__ */ a("div", { class: "kv-spotlight-metric", children: [
              /* @__PURE__ */ a("span", { class: "kv-spotlight-label", children: i(e, "kpiContext") }),
              /* @__PURE__ */ a("span", { id: "kv-ctx-tokens", class: "kv-hero-tokens tabular", children: [
                ne(u),
                " / ",
                ne(f)
              ] }),
              /* @__PURE__ */ a("span", { id: "kv-ctx-pct", class: "kv-ctx-pct tabular", children: [
                m,
                "%"
              ] })
            ] }),
            /* @__PURE__ */ a("div", { class: "kv-badges-row", children: [
              /* @__PURE__ */ a(
                "span",
                {
                  id: "kv-watermark-badge",
                  class: `badge ${g ? "is-danger" : k ? "is-warn" : "is-ok"}`,
                  children: b
                }
              ),
              r?.model && /* @__PURE__ */ a("span", { id: "kv-model-badge", class: "badge", children: r.model }),
              /* @__PURE__ */ a(
                "span",
                {
                  id: "kv-temp-badge",
                  class: `badge ${A === "hot" ? "is-ok" : A === "warm" ? "is-warn" : ""}`,
                  children: i(
                    e,
                    A === "hot" ? "tempHot" : A === "warm" ? "tempWarm" : "tempCold"
                  )
                }
              ),
              /* @__PURE__ */ a("span", { id: "kv-ttl-badge", class: "badge tabular", children: P })
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-dual-track", role: "progressbar", "aria-valuenow": m, "aria-valuemin": 0, "aria-valuemax": 100, children: [
            /* @__PURE__ */ a("div", { class: "kv-track-ghost", style: { width: `${y}%` } }),
            /* @__PURE__ */ a(
              "div",
              {
                class: `kv-track-fill ${T}`,
                style: { width: `${m}%` }
              }
            )
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-synth-note", children: te })
        ] }),
        /* @__PURE__ */ a("div", { id: "kv-guidance-bar", class: `kv-guidance-bar ${pe.tone}`, "data-popout-hide": "true", children: [
          /* @__PURE__ */ a("span", { children: pe.text }),
          /* @__PURE__ */ a("div", { class: "card-actions", children: [
            N && /* @__PURE__ */ a(
              "button",
              {
                id: "kv-guidance-error-btn",
                type: "button",
                class: "btn btn-sm",
                onClick: () => n.setErrorViewerOpen(!t.errorViewerOpen),
                children: i(e, t.errorViewerOpen ? "guidanceHideErrorBtn" : "guidanceViewErrorBtn")
              }
            ),
            (pe.showHandoffBtn || g) && /* @__PURE__ */ a(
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
        t.errorViewerOpen && N && /* @__PURE__ */ a("div", { id: "kv-error-viewer", class: "kv-error-viewer", children: [
          /* @__PURE__ */ a("div", { class: "kv-handoff-header", children: [
            /* @__PURE__ */ a("div", { class: "kv-badges-row", children: [
              /* @__PURE__ */ a("span", { class: `badge ${pe.errorIsPrevious ? "is-warn" : "is-danger"}`, children: i(e, pe.errorIsPrevious ? "errorBadgePrevious" : "errorBadgeLatest") }),
              (N.checkKey || N.name || N.command || N.summaryHeader) && /* @__PURE__ */ a(
                "span",
                {
                  class: "badge",
                  title: N.command || N.summaryHeader || N.name || "",
                  children: N.checkKey || N.name || N.command || N.summaryHeader
                }
              ),
              Se !== null && /* @__PURE__ */ a("span", { class: "badge tabular", children: i(e, "errorMetaExit", { code: Se }) }),
              N.files.length > 0 && /* @__PURE__ */ a("span", { class: "badge", children: i(e, "errorMetaFile", { file: N.files.join(", ") }) })
            ] }),
            /* @__PURE__ */ a(
              "button",
              {
                id: "kv-error-close-btn",
                type: "button",
                class: "btn btn-sm btn-ghost",
                title: i(e, "errorViewerCloseTip"),
                onClick: () => n.setErrorViewerOpen(!1),
                children: /* @__PURE__ */ a(un, {})
              }
            )
          ] }),
          /* @__PURE__ */ a("pre", { class: "kv-error-excerpt", children: dt })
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
                        /* @__PURE__ */ a(Ht, {}),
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
                      children: /* @__PURE__ */ a(un, {})
                    }
                  )
                ] })
              ] }),
              /* @__PURE__ */ a("div", { class: "kv-handoff-warmth", children: qe }),
              /* @__PURE__ */ a("div", { class: "kv-handoff-controls", children: [
                /* @__PURE__ */ a("label", { for: "kv-handoff-greeting", children: i(e, "handoffGreetingLabel") }),
                /* @__PURE__ */ a(
                  "select",
                  {
                    id: "kv-handoff-greeting",
                    class: "kv-handoff-select",
                    value: t.handoffGreeting.mode,
                    title: i(e, "handoffGreetingTip"),
                    onChange: (R) => n.setHandoffGreetingMode(
                      R.target.value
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
                    onInput: (R) => n.setHandoffGreetingCustom(R.target.value)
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
                    children: Le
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
                    children: ut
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
                    children: J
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
              /* @__PURE__ */ a("span", { class: "tabular", children: S })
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
              class: `kv-ttl-fill ${F <= 0 ? "is-cold" : F < 60 ? "is-warn" : ""}`,
              style: { width: `${B}%` }
            }
          ) })
        ] }),
        t.isPopoutWindow && t.popoutShowQuota && /* @__PURE__ */ a(
          "button",
          {
            id: "popout-quota-strip",
            type: "button",
            class: `popout-quota-strip ${xe ? "" : "hidden"}`,
            "aria-label": i(e, "quotaClickRefreshTip"),
            title: i(e, "quotaClickRefreshTip"),
            onClick: () => void n.refreshQuota(),
            children: [
              /* @__PURE__ */ a("div", { class: "popout-quota-col", "data-level": W(w), children: [
                /* @__PURE__ */ a("div", { class: "popout-quota-head", children: [
                  /* @__PURE__ */ a("span", { class: "popout-quota-label", children: i(e, "quota5hShort") }),
                  /* @__PURE__ */ a("span", { class: "popout-quota-val tabular", children: [
                    w !== null ? `${w}%` : "--",
                    Te > 0 ? ` · ${at(Te, w ?? 0, e)}` : ""
                  ] })
                ] }),
                /* @__PURE__ */ a("span", { class: "popout-quota-track", children: /* @__PURE__ */ a("span", { class: "popout-quota-fill", style: { width: `${w ?? 0}%` } }) })
              ] }),
              /* @__PURE__ */ a("div", { class: "popout-quota-col", "data-level": W(ie), children: [
                /* @__PURE__ */ a("div", { class: "popout-quota-head", children: [
                  /* @__PURE__ */ a("span", { class: "popout-quota-label", children: i(e, "quotaWkShort") }),
                  /* @__PURE__ */ a("span", { class: "popout-quota-val tabular", children: [
                    ie !== null ? `${ie}%` : "--",
                    Ce > 0 ? ` · ${at(Ce, ie ?? 0, e)}` : ""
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
            Ee && /* @__PURE__ */ a("span", { id: "popout-handoff-status", class: "popout-handoff-status", role: "status", children: Ee })
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "kv-kpi-grid", children: [
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiCacheHit") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-hit", class: "kv-kpi-value tabular", children: G }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: _e.length > 0 ? `${_e.length} turns` : i(e, "noTranscriptUsage") })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiGuardSaved") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-saved", class: "kv-kpi-value tabular", children: ne(_) }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: [
              i(e, "guardSavedSub", { rate: `${K}%` }),
              " · ",
              Y(re)
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiCacheBusts") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-busts", class: "kv-kpi-value tabular", children: Q }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub", children: r?.latestBustReason || i(e, "bustAwaiting") })
          ] }),
          /* @__PURE__ */ a("div", { class: "kv-kpi-cell", children: [
            /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "kpiRePrefillWaste") }),
            /* @__PURE__ */ a("span", { id: "kv-kpi-waste", class: "kv-kpi-value tabular", children: ae }),
            /* @__PURE__ */ a("span", { class: "kv-kpi-sub", children: i(e, "ttlBarLabel") })
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "kv-subgrid", "data-popout-hide": "true", children: [
          Ke > 0 && /* @__PURE__ */ a(me, { children: [
            /* @__PURE__ */ a("div", { class: "kv-ttl-head", children: /* @__PURE__ */ a("strong", { children: i(e, "compTitle") }) }),
            /* @__PURE__ */ a("div", { class: "kv-comp-bar", children: fn.map((R) => {
              const j = Number(Be[R.key] ?? 0);
              if (j <= 0) return null;
              const le = Math.max(2, Math.round(j / Ke * 100));
              return /* @__PURE__ */ a(
                "div",
                {
                  class: `kv-comp-seg-${R.key}`,
                  style: { width: `${le}%` },
                  title: `${R.label}: ${ne(j)}`
                },
                R.key
              );
            }) }),
            /* @__PURE__ */ a("div", { class: "kv-comp-legend", children: fn.map((R) => {
              const j = Number(Be[R.key] ?? 0);
              return j <= 0 ? null : /* @__PURE__ */ a("span", { class: "kv-comp-legend-item tabular", children: [
                /* @__PURE__ */ a("span", { class: `kv-comp-dot kv-comp-seg-${R.key}`, "aria-hidden": "true" }),
                /* @__PURE__ */ a("span", { children: [
                  R.label,
                  " ",
                  ne(j)
                ] })
              ] }, R.key);
            }) })
          ] }),
          _e.length > 0 && /* @__PURE__ */ a("div", { children: [
            /* @__PURE__ */ a("div", { class: "kv-ttl-head", children: /* @__PURE__ */ a("span", { children: i(e, t.palette === "sakura" ? "turnsLegendSakura" : "turnsLegend") }) }),
            /* @__PURE__ */ a("div", { class: "kv-turns-strip", children: _e.slice(-24).map((R, j) => {
              const le = Math.max(0, Math.min(100, Math.round(R.cacheHitPct ?? 0))), ge = R.busted ? "kv-turn-bar is-bust" : le >= 85 ? "kv-turn-bar" : "kv-turn-bar is-mid";
              return /* @__PURE__ */ a(
                "div",
                {
                  class: ge,
                  style: { height: `${Math.max(18, le)}%` },
                  title: `Turn ${j + 1}: ${le}%`
                },
                j
              );
            }) })
          ] })
        ] })
      ]
    }
  );
}
const Ct = 4400;
function Ya({ state: t, store: n }) {
  const { locale: e } = t, o = t.safety?.audit, r = o?.status ?? t.safety?.status ?? "not_detected", s = o?.precheckCalls ?? 0, c = o?.heavyCalls ?? 0, u = c > 0 ? Math.round((o?.heavyCharsTotal ?? 0) / c / 1e3) : 0, f = o?.rateLimit429Count ?? 0, l = o?.fallbackEscalationCount ?? 0, m = o?.stage1Total ?? 0, y = o?.recognizedLines ?? 0, d = o?.bytesScanned ?? 0, g = Math.min(100, Math.round(s / Ct * 100));
  let k = "badge", T = i(e, "safetyBadgeNotDetected"), h = i(e, "safetyInlineNotDetected");
  return r === "disabled" ? (T = i(e, "safetyBadgeDisabled"), h = i(e, "safetyInlineDisabled")) : r === "no_safety_events" || r === "no_events" ? (k = "badge is-ok", T = i(e, "safetyBadgeNoEvents"), h = i(e, "safetyInlineNoEvents", { bytes: Y(d) })) : r === "ok" ? (k = "badge is-ok", T = i(e, "safetyBadgeOk"), h = i(e, "safetyInlineOk", {
    pre: s,
    lim: Ct,
    heavy: c
  })) : r === "warn" || r === "near_limit" ? (k = "badge is-warn", T = i(e, "safetyBadgeWarn"), h = i(e, "safetyInlineWarn", {
    pre: s,
    lim: Ct,
    pct: g
  })) : r === "heavy_burst" || r === "burst" ? (k = "badge is-warn", T = i(e, "safetyBadgeBurst"), h = i(e, "safetyInlineBurst", { heavy: c })) : (r === "429_avalanche" || r === "avalanche") && (k = "badge is-danger", T = i(e, "safetyBadgeAvalanche"), h = i(e, "safetyInlineAvalanche", {
    c429: f + l,
    heavy: c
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
            /* @__PURE__ */ a("span", { id: "safety-status-badge", class: k, children: T }),
            /* @__PURE__ */ a("span", { id: "safety-inline-msg", class: "safety-inline-msg", children: h })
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
                children: /* @__PURE__ */ a(Ht, {})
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
                  /* @__PURE__ */ a("span", { id: "safety-kpi-precheck", class: "kv-kpi-value tabular", children: s }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, g >= 75 ? "safetyPreSubWarn" : "safetyPreSubOk", {
                    pct: g
                  }) })
                ] }),
                /* @__PURE__ */ a("div", { class: "safety-kpi-card", title: i(e, "safetyKpiHeavyTip"), children: [
                  /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "safetyKpiHeavy") }),
                  /* @__PURE__ */ a("span", { id: "safety-kpi-heavy", class: "kv-kpi-value tabular", children: i(e, "safetyHeavyCountFmt", { count: c }) }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, "safetyAvgCharsFmt", { avgK: u }) })
                ] }),
                /* @__PURE__ */ a("div", { class: "safety-kpi-card", title: i(e, "safetyKpiHiddenTip"), children: [
                  /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "safetyKpiHidden") }),
                  /* @__PURE__ */ a("span", { id: "safety-kpi-hidden", class: "kv-kpi-value tabular", children: m }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, "safetyReqsFmt", { lines: y }) })
                ] }),
                /* @__PURE__ */ a("div", { class: "safety-kpi-card", title: i(e, "safetyKpi429Tip"), children: [
                  /* @__PURE__ */ a("span", { class: "kv-kpi-label", children: i(e, "safetyKpi429") }),
                  /* @__PURE__ */ a("span", { id: "safety-kpi-429", class: "kv-kpi-value tabular", children: f }),
                  /* @__PURE__ */ a("span", { class: "kv-kpi-sub tabular", children: i(e, "safety429SubFmt", { esc: l }) })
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
function Za({ state: t }) {
  const { locale: n } = t, e = t.stats?.stats, o = e?.totalRawBytes ?? 0, r = e?.totalReturnedBytes ?? 0, s = e?.keptOutBytes ?? Math.max(0, o - r), c = Math.max(0, Math.min(100, Math.round(e?.savingsPercent ?? 0))), u = o > 0 ? Math.max(0, 100 - c) : 0, f = e?.tokensKeptOut ?? 0, l = e?.chunksCount ?? 0, m = e?.sourcesCount ?? 0, y = t.stats?.netRoi, d = !!(y && y.trackedSessions > 0), g = y?.currentToolLoading || "fast-eager", k = y?.recommendedToolLoading || g, T = y?.netTokensSingleTurn ?? 0, h = !!(y && y.recommendedToolLoading === "lazy" && g !== "lazy" && y.recommendation);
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
          /* @__PURE__ */ a("span", { id: "savings-pct-badge", class: "badge is-ok tabular", children: i(n, "pctSaved", { rate: `${c}%` }) })
        ] }) }),
        /* @__PURE__ */ a("div", { class: "savings-progress-wrap", title: i(n, "savingsBarTip"), children: [
          /* @__PURE__ */ a("div", { class: "savings-progress-labels", children: [
            /* @__PURE__ */ a("span", { children: [
              i(n, "contextSaved"),
              ": ",
              /* @__PURE__ */ a("strong", { children: Y(s) })
            ] }),
            /* @__PURE__ */ a("span", { children: [
              i(n, "returnedTip"),
              ": ",
              /* @__PURE__ */ a("strong", { children: Y(r) })
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "savings-dual-track", children: [
            /* @__PURE__ */ a(
              "div",
              {
                id: "savings-kept-bar",
                class: "savings-saved-fill",
                style: { width: `${c}%` },
                title: `${i(n, "keptOutTip")}: ${Y(s)}`
              }
            ),
            /* @__PURE__ */ a(
              "div",
              {
                id: "savings-used-bar",
                class: "savings-used-fill",
                style: { width: `${u}%` },
                title: `${i(n, "returnedTip")}: ${Y(r)}`
              }
            )
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "metrics-grid", children: [
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricReductionTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricReductionTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-reduction-rate", class: "metric-tile-val tabular", children: [
              c,
              "%"
            ] }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "metricReductionDesc") })
          ] }),
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricTokensTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricTokensTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-tokens-saved", class: "metric-tile-val tabular", children: [
              "~",
              ne(f)
            ] }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: [
              i(n, "metricTokensDescPrefix"),
              " ",
              Y(s)
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricFilteredTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricFilteredTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-data-filtered", class: "metric-tile-val tabular", children: [
              Y(o),
              " → ",
              Y(r)
            ] }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "metricFilteredDesc") })
          ] }),
          /* @__PURE__ */ a("div", { class: "metric-tile", title: i(n, "metricChunksTip"), children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "metricChunksTitle") }),
            /* @__PURE__ */ a("span", { id: "metric-search-chunks", class: "metric-tile-val tabular", children: l }),
            /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: m === 1 ? i(n, "inSourcesOne") : i(n, "inSourcesMany", { n: m }) })
          ] })
        ] }),
        d && y ? /* @__PURE__ */ a("div", { id: "net-roi-section", class: "savings-progress-wrap", children: [
          /* @__PURE__ */ a("div", { class: "card-head", children: /* @__PURE__ */ a("div", { class: "card-title-group", children: [
            /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "netRoiTitle") }),
            /* @__PURE__ */ a(
              "span",
              {
                id: "net-roi-mode-badge",
                class: `badge tabular ${g === "lazy" ? "is-ok" : "is-accent"}`,
                children: g
              }
            )
          ] }) }),
          /* @__PURE__ */ a("div", { class: "metrics-grid", children: [
            /* @__PURE__ */ a("div", { class: "metric-tile", children: [
              /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "netRoiZeroTriggerTitle") }),
              /* @__PURE__ */ a("span", { id: "net-roi-zero-trigger", class: "metric-tile-val tabular", children: [
                y.zeroTriggerPct,
                "%"
              ] }),
              /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "netRoiZeroTriggerDesc", {
                zero: y.zeroTriggerSessions,
                tracked: y.trackedSessions
              }) })
            ] }),
            /* @__PURE__ */ a("div", { class: "metric-tile", children: [
              /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "netRoiStandingTaxTitle") }),
              /* @__PURE__ */ a("span", { id: "net-roi-standing-tax", class: "metric-tile-val tabular", children: ne(y.totalStandingTaxTokens) }),
              /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "netRoiStandingTaxDesc", {
                rate: y.standingTaxTokensPerSession
              }) })
            ] }),
            /* @__PURE__ */ a("div", { class: "metric-tile", children: [
              /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "netRoiHonestSavedTitle") }),
              /* @__PURE__ */ a("span", { id: "net-roi-honest-saved", class: "metric-tile-val tabular", children: ne(y.honestTokensSaved) }),
              /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "netRoiHonestSavedDesc", {
                active: y.activeSessions
              }) })
            ] }),
            /* @__PURE__ */ a("div", { class: "metric-tile", children: [
              /* @__PURE__ */ a("span", { class: "metric-tile-title", children: i(n, "netRoiSingleTurnTitle") }),
              /* @__PURE__ */ a("span", { id: "net-roi-single-turn", class: "metric-tile-val tabular", children: `${T >= 0 ? "+" : "-"}${ne(Math.abs(T))}` }),
              /* @__PURE__ */ a("span", { class: "metric-tile-desc", children: i(n, "netRoiSingleTurnDesc", { rec: k }) })
            ] })
          ] }),
          h ? /* @__PURE__ */ a("div", { id: "net-roi-recommendation", class: "version-update-banner", role: "status", children: y.recommendation }) : null
        ] }) : null
      ]
    }
  );
}
function Ja(t) {
  if (!t) return "";
  const n = t.replace(/\\/g, "/").split("/").filter(Boolean);
  return n.length <= 3 ? n.join("/") : n.slice(-3).join("/");
}
function Xa({ state: t, store: n }) {
  const { locale: e } = t, o = t.resume?.recentSources ?? [], r = (t.resume?.recentEvents ?? []).filter(
    (u) => u.kind === "interception" || u.kind === "cli_filter" || u.kind === "dedup"
  ), s = t.scope === "app" ? "purgeAppBtn" : t.scope === "lifetime" ? "purgeLifetimeBtn" : "purgeConvBtn", c = t.scope === "app" ? "purgeAppTip" : t.scope === "lifetime" ? "purgeLifetimeTip" : "purgeConvTip";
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
              onInput: (u) => n.setSearchQuery(u.target.value),
              onKeyDown: (u) => {
                u.key === "Enter" && !u.isComposing && n.executeSearch();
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
          !t.searchLoading && !t.searchError && t.searchMode === "search" && t.searchHits.map((u, f) => {
            const l = u.snippet || "", m = l.length > 260 ? `${l.slice(0, 260)}...` : l;
            return /* @__PURE__ */ a("div", { class: "result-item", children: [
              /* @__PURE__ */ a("div", { class: "result-head", children: [
                /* @__PURE__ */ a("span", { class: "result-title", children: u.title || u.sourceId }),
                /* @__PURE__ */ a("span", { class: "result-badge", children: [
                  "RRF: ",
                  Number(u.rrfScore) || 0
                ] })
              ] }),
              /* @__PURE__ */ a("div", { class: "result-body", children: m })
            ] }, `${u.sourceId}-${u.ord}-${f}`);
          }),
          !t.searchLoading && !t.searchError && t.searchMode === "chunks" && t.searchChunks.map((u, f) => {
            const l = typeof u.body == "string" ? u.body : String(u.body ?? ""), m = l.length > 380 ? `${l.slice(0, 380)}...` : l;
            return /* @__PURE__ */ a("div", { class: "result-item", children: [
              /* @__PURE__ */ a("div", { class: "result-head", children: [
                /* @__PURE__ */ a("span", { class: "result-title", children: [
                  u.title || t.searchChunksLabel,
                  " [",
                  i(e, "chunkLabel", { i: f + 1, total: t.searchChunks.length }),
                  "]"
                ] }),
                /* @__PURE__ */ a("span", { class: "result-badge", children: [
                  l.length,
                  " B"
                ] })
              ] }),
              /* @__PURE__ */ a("div", { class: "result-body", children: m })
            ] }, `${u.ord}-${f}`);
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
                title: i(e, c),
                onClick: () => void n.purgeScope(),
                children: i(e, s)
              }
            )
          ] }),
          t.purgeError && /* @__PURE__ */ a("div", { class: "muted-note val-danger", children: t.purgeError }),
          /* @__PURE__ */ a("div", { id: "sources-list", class: "sources-list", children: [
            !t.resume && /* @__PURE__ */ a("div", { class: "muted-note", children: i(e, "loadingSources") }),
            t.resume && r.length === 0 && o.length === 0 && /* @__PURE__ */ a("div", { class: "muted-note", children: i(e, "noSourcesView") }),
            r.map((u) => {
              const f = u.kind === "cli_filter", l = u.kind === "dedup", m = f ? "is-filter" : l ? "is-dedup" : "is-block", y = f ? "source-action-filter" : l ? "source-action-dedup" : "source-action-block", d = f ? i(e, "filteredPrefix", { key: u.key || "cli" }) : l ? i(e, "dedupPrefix", { tool: u.tool || "" }) : i(e, "blockedPrefix", { tool: u.tool || "" }), g = Math.max(0, Number(u.sandboxBytes || 0) - Number(u.returnedBytes || 0));
              return /* @__PURE__ */ a("div", { class: "source-row", children: [
                /* @__PURE__ */ a("div", { class: "source-left", children: [
                  /* @__PURE__ */ a("span", { class: `source-dot ${m}`, "aria-hidden": "true" }),
                  /* @__PURE__ */ a("span", { class: "truncate", children: [
                    /* @__PURE__ */ a("span", { class: y, children: d }),
                    " ",
                    /* @__PURE__ */ a("span", { children: Ja(u.path || u.tool || "") })
                  ] })
                ] }),
                /* @__PURE__ */ a("div", { class: "source-right tabular", children: [
                  /* @__PURE__ */ a("span", { class: y, children: Y(g) }),
                  /* @__PURE__ */ a("span", { class: "muted-note", children: i(e, "savedWord") })
                ] })
              ] }, `ev-${u.seq}`);
            }),
            o.map((u) => {
              const f = i(e, u.chunkCount === 1 ? "chunkOne" : "chunkMany");
              return /* @__PURE__ */ a(
                "button",
                {
                  type: "button",
                  class: "source-row is-clickable",
                  "data-source-id": u.id,
                  "data-source-label": u.label,
                  title: i(e, "clickToInspectSource", { label: u.label }),
                  onClick: () => void n.inspectSource(u.id, u.label),
                  children: [
                    /* @__PURE__ */ a("span", { class: "source-left", children: [
                      /* @__PURE__ */ a("span", { class: "source-dot is-index", "aria-hidden": "true" }),
                      /* @__PURE__ */ a("span", { class: "truncate", children: u.label })
                    ] }),
                    /* @__PURE__ */ a("span", { class: "source-right tabular", children: [
                      /* @__PURE__ */ a("span", { children: Y(u.bytesTotal) }),
                      /* @__PURE__ */ a("span", { class: "muted-note", children: [
                        "(",
                        u.chunkCount,
                        " ",
                        f,
                        ")"
                      ] })
                    ] })
                  ]
                },
                u.id
              );
            })
          ] })
        ] })
      ]
    }
  );
}
const $t = "agy-dart-ui-theme", Kt = "agy-dart-ui-palette", ct = [
  "macaron",
  "sakura",
  "unit00",
  "kairos",
  "pandora",
  "echo3",
  "candy",
  "classic"
], ei = ["auto", "light", "mocha"];
function qt(t) {
  const n = String(t ?? "").trim().toLowerCase();
  return ct.includes(n) ? n : "macaron";
}
function Ut(t) {
  const n = String(t ?? "").trim().toLowerCase();
  return n === "light" || n === "mocha" || n === "auto" ? n : "auto";
}
function ot(t, n) {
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
function ti(t, n, e = !1) {
  const o = qt(t), r = n === "mocha";
  switch (o) {
    case "classic":
      return r ? "#09090f" : e ? "#eef2f6" : "#ffffff";
    case "sakura":
      return r ? "#1A0E14" : "#FFF5F8";
    case "unit00":
      return r ? "#0A141E" : "#F8FCFF";
    case "kairos":
      return r ? "#0E1117" : "#E9EDF3";
    case "pandora":
      return r ? "#14171D" : "#EDE1C5";
    case "echo3":
      return r ? "#0A0B1E" : "#E4EEF6";
    case "candy":
      return r ? "#111520" : "#F4F4F0";
    case "macaron":
    default:
      return r ? "#0F1116" : "#F4F4F0";
  }
}
function ni(t = typeof document < "u" ? document : null, n = typeof localStorage < "u" ? localStorage : null) {
  const e = t?.documentElement?.getAttribute("data-saved-theme-mode")?.trim().toLowerCase() ?? "";
  if (e === "light" || e === "mocha" || e === "auto")
    return e;
  try {
    if (n)
      return Ut(n.getItem($t));
  } catch {
  }
  return "auto";
}
function ai(t = typeof document < "u" ? document : null, n = typeof localStorage < "u" ? localStorage : null) {
  const e = t?.documentElement?.getAttribute("data-saved-palette")?.trim().toLowerCase() ?? "";
  if (ct.includes(e))
    return e;
  try {
    if (n)
      return qt(n.getItem(Kt));
  } catch {
  }
  return "macaron";
}
function Ze(t, n = {}) {
  const e = Ut(t), o = ot(e, n.matchMediaFn), r = n.doc !== void 0 ? n.doc : typeof document < "u" ? document : null, s = n.storage !== void 0 ? n.storage : typeof localStorage < "u" ? localStorage : null, c = r?.documentElement;
  if (c && (c.dataset.themeMode = e, c.setAttribute("data-theme", o), (n.persist || c.getAttribute("data-saved-theme-mode")) && c.setAttribute("data-saved-theme-mode", e)), n.persist)
    try {
      s?.setItem($t, e);
    } catch {
    }
  return { themeMode: e, effectiveTheme: o };
}
function Lt(t, n = {}) {
  const e = qt(t), o = n.doc !== void 0 ? n.doc : typeof document < "u" ? document : null, r = n.storage !== void 0 ? n.storage : typeof localStorage < "u" ? localStorage : null, s = o?.documentElement;
  if (s && (s.setAttribute("data-palette", e), (n.persist || s.getAttribute("data-saved-palette")) && s.setAttribute("data-saved-palette", e)), n.persist)
    try {
      r?.setItem(Kt, e);
    } catch {
    }
  return e;
}
function be(t, n, e = typeof document < "u" ? document : null) {
  const o = e?.documentElement?.getAttribute("data-popout") === "1", r = ti(t, n, o);
  if (e) {
    let s = e.getElementById("theme-color-meta") ?? e.querySelector('meta[name="theme-color"]');
    !s && e.head && (s = e.createElement("meta"), s.id = "theme-color-meta", s.setAttribute("name", "theme-color"), e.head.appendChild(s)), s?.setAttribute("content", r);
  }
  return r;
}
function ii(t = {}) {
  const n = t.doc !== void 0 ? t.doc : typeof document < "u" ? document : null, e = t.storage !== void 0 ? t.storage : typeof localStorage < "u" ? localStorage : null, o = t.win !== void 0 ? t.win : typeof window < "u" ? window : null;
  let r = ni(n, e), s = ai(n, e);
  try {
    const l = t.search ?? o?.location?.search ?? "", m = new URLSearchParams(l);
    if (m.get("popout") === "1" && m.get("frameless") === "1") {
      const y = m.get("theme")?.trim().toLowerCase();
      (y === "light" || y === "mocha") && (r = y);
      const d = m.get("palette")?.trim().toLowerCase();
      d && ct.includes(d) && (s = d);
    }
  } catch {
  }
  const c = o && typeof o.matchMedia == "function" ? (l) => o.matchMedia(l) : void 0, { effectiveTheme: u } = Ze(r, { doc: n, storage: e, matchMediaFn: c });
  Lt(s, { doc: n, storage: e }), be(s, u, n);
  const f = [];
  if (o && typeof o.addEventListener == "function") {
    const l = (m) => {
      if (m.key === Kt && m.newValue) {
        s = Lt(m.newValue, { doc: n, storage: e });
        const y = ot(r, c);
        be(s, y, n), t.onChange?.({ themeMode: r, effectiveTheme: y, palette: s });
      } else if (m.key === $t && m.newValue) {
        const y = Ze(m.newValue, { doc: n, storage: e, matchMediaFn: c });
        r = y.themeMode, be(s, y.effectiveTheme, n), t.onChange?.({ themeMode: r, effectiveTheme: y.effectiveTheme, palette: s });
      }
    };
    if (o.addEventListener("storage", l), f.push(() => o.removeEventListener("storage", l)), typeof o.matchMedia == "function") {
      const m = o.matchMedia("(prefers-color-scheme: dark)"), y = () => {
        if (Ut(n?.documentElement?.dataset.themeMode ?? r) === "auto") {
          const g = Ze("auto", { doc: n, storage: e, matchMediaFn: c });
          be(s, g.effectiveTheme, n), t.onChange?.({ themeMode: g.themeMode, effectiveTheme: g.effectiveTheme, palette: s });
        }
      };
      typeof m.addEventListener == "function" && (m.addEventListener("change", y), f.push(() => m.removeEventListener("change", y)));
    }
  }
  return () => {
    for (const l of f) l();
  };
}
function hn(t) {
  if (typeof t != "string") return null;
  const n = t.trim();
  if (!n) return null;
  try {
    const e = new URL(n);
    if (e.protocol === "https:" || e.protocol === "http:")
      return e.href;
  } catch {
    return null;
  }
  return null;
}
const oi = [
  { id: "kv-cache-card", fullKey: "navCtxOverview", shortKey: "navCtxShort" },
  { id: "safety-audit-card", fullKey: "navSafetyMonitor", shortKey: "navSafetyShort" },
  { id: "watchdog-card", fullKey: "navWatchdog", shortKey: "navWatchdogShort" },
  { id: "savings-breakdown-card", fullKey: "navSavings", shortKey: "navSavingsShort" },
  { id: "search-inspector-card", fullKey: "navSearch", shortKey: "navSearchShort" },
  { id: "exempt-accordion", fullKey: "navExempt", shortKey: "navExemptShort" },
  { id: "gates-health-accordion", fullKey: "navHealth", shortKey: "navHealthShort" }
], St = {
  macaron: "paletteMacaron",
  sakura: "paletteSakura",
  unit00: "paletteUnit00",
  kairos: "paletteKairos",
  pandora: "palettePandora",
  echo3: "paletteEcho3",
  candy: "paletteCandy",
  classic: "paletteClassic"
}, mn = {
  auto: "themeModeAutoShort",
  light: "themeModeLight",
  mocha: "themeModeMochaShort"
}, gn = [
  { id: "auto", key: "updateSourceAuto" },
  { id: "official", key: "updateSourceOfficial" },
  { id: "cn", key: "updateSourceCn" }
];
function vn(t) {
  return t <= 15 ? "quota-mini-fill is-danger" : t <= 35 ? "quota-mini-fill is-warn" : "quota-mini-fill";
}
function ri({ state: t, store: n }) {
  const { locale: e } = t, o = ya(null), [r, s] = Nt(!1);
  Qe(() => {
    const S = o.current;
    if (!S || typeof ResizeObserver > "u") return;
    const _ = new ResizeObserver((K) => {
      const re = K[0]?.contentRect?.width ?? 800;
      s(re < 560);
    });
    return _.observe(S), () => _.disconnect();
  }, []);
  const c = t.quota && "quota" in t.quota ? t.quota.quota : t.island?.quota, u = c?.gemini ?? c?.thirdParty ?? null, f = u?.fiveHour?.remainingPct, l = u?.weekly?.remainingPct, m = u?.fiveHour?.resetAtMs ?? 0, y = u?.weekly?.resetAtMs ?? 0, d = typeof f == "number" || typeof l == "number", g = !!t.island?.keepalive?.enabled, k = t.island?.keepalive?.usedCount ?? 0, T = t.island?.keepalive?.maxCount ?? t.globalKeepaliveMax ?? 0, h = t.island?.activeConversationTitle?.trim() ?? "", x = t.autoFollow ? h ? i(e, "autoFollowOnWithTargetLabel", { target: h }) : i(e, "autoFollowOnLabel") : h ? i(e, "autoFollowLockedWithTargetLabel", { target: h }) : i(e, "autoFollowLockedLabel"), b = t.versionStatus, F = !!(b && b.ok && !("error" in b)) && b && "status" in b && (b.status === "update" || b.status === "update_available") && "latestVersion" in b && !!b.latestVersion, L = b && "error" in b ? b.error : "", A = !t.versionBannerDismissed && (!!F || !!L || !!t.versionInstalledMessage || !!t.versionUpdateError), B = t.disconnected ? i(e, "disconnected") : t.refreshing || t.loading ? i(e, "updating") : i(e, "updatedAt", {
    t: t.lastUpdatedMs ? new Date(t.lastUpdatedMs).toLocaleTimeString([], {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit"
    }) : "--"
  }), O = t.scope === "app" ? i(e, "scopeBannerApp") : t.scope === "lifetime" ? i(e, "scopeBannerLifetime") : i(e, "scopeBannerConv"), P = t.popoutState === "opening" ? i(e, "popoutOpeningLabel") : t.popoutState === "opened" ? i(e, "popoutOpenedLabel") : t.popoutState === "focused" ? i(e, "popoutFocusedLabel") : t.popoutState === "failed" ? i(e, "popoutFailedLabel") : i(e, "popoutOpenLabel");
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
            children: t.versionChecking ? i(e, "versionCheckingBtn") : F && b && "latestVersion" in b && b.latestVersion ? i(e, "versionUpdateAvailableBtn", { version: b.latestVersion }) : i(e, "versionCheckBtn")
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
                  gn.find((S) => S.id === t.updateSource)?.key ?? "updateSourceAuto"
                )
              ]
            }
          ),
          t.updateSourceMenuOpen && /* @__PURE__ */ a("div", { class: "fold-menu", id: "update-source-menu", role: "menu", children: [
            /* @__PURE__ */ a("div", { class: "fold-section-title", children: i(e, "updateSourceTip") }),
            gn.map((S) => /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                role: "menuitemradio",
                "aria-checked": t.updateSource === S.id,
                class: `appearance-option ${t.updateSource === S.id ? "is-active" : ""}`,
                onClick: () => n.setUpdateSource(S.id),
                children: i(e, S.key)
              },
              S.id
            ))
          ] })
        ] })
      ] }),
      /* @__PURE__ */ a("div", { class: "topbar-right", children: [
        c?.manualOnly && !c?.available ? /* @__PURE__ */ a(
          "button",
          {
            id: "quota-manual-refresh",
            type: "button",
            class: "toggle-chip",
            title: i(e, "quotaClickRefreshTip"),
            onClick: () => void n.refreshQuota(),
            children: i(e, "quotaClickRefreshTip")
          }
        ) : /* @__PURE__ */ a(
          "button",
          {
            id: "quota-header-card",
            type: "button",
            class: "quota-header-card",
            title: t.quotaRefreshing ? i(e, "quotaTipRefreshing") : t.quotaStale ? i(e, "quotaTipStale") : i(e, "quotaTipSynced", {
              ago: Ba(t.quotaFetchedAtMs, e)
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
              d ? /* @__PURE__ */ a(me, { children: [
                /* @__PURE__ */ a("span", { class: "quota-window-item tabular", children: [
                  /* @__PURE__ */ a("span", { children: i(e, "quota5hShort") }),
                  /* @__PURE__ */ a("span", { class: "quota-mini-bar", children: /* @__PURE__ */ a(
                    "span",
                    {
                      class: vn(f ?? 100),
                      style: { width: `${Math.max(0, Math.min(100, f ?? 100))}%` }
                    }
                  ) }),
                  /* @__PURE__ */ a("span", { children: [
                    f ?? "--",
                    "%"
                  ] }),
                  /* @__PURE__ */ a("span", { children: at(m, f ?? 100, e) })
                ] }),
                /* @__PURE__ */ a("span", { class: "quota-window-item tabular", "data-popout-hide": "true", children: [
                  /* @__PURE__ */ a("span", { children: i(e, "quotaWkShort") }),
                  /* @__PURE__ */ a("span", { class: "quota-mini-bar", children: /* @__PURE__ */ a(
                    "span",
                    {
                      class: vn(l ?? 100),
                      style: { width: `${Math.max(0, Math.min(100, l ?? 100))}%` }
                    }
                  ) }),
                  /* @__PURE__ */ a("span", { children: [
                    l ?? "--",
                    "%"
                  ] }),
                  /* @__PURE__ */ a("span", { children: at(y, l ?? 100, e) })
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
            class: `keepalive-group ${g ? "is-on" : ""}`,
            children: [
              /* @__PURE__ */ a(
                "button",
                {
                  id: "kv-keepalive-toggle-btn",
                  type: "button",
                  class: "keepalive-pill-btn",
                  title: i(e, "kvKeepaliveTip"),
                  onClick: () => void n.setTtlKeepalive({
                    enabled: !g,
                    maxCount: Math.max(1, T || 3)
                  }),
                  children: [
                    /* @__PURE__ */ a("span", { class: "keepalive-dot", "aria-hidden": "true" }),
                    /* @__PURE__ */ a("span", { children: [
                      i(e, "kvKeepaliveLabel"),
                      " (",
                      k,
                      "/",
                      T,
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
                /* @__PURE__ */ a("div", { class: "theme-mode-row", children: [1, 3, 5, 10].map((S) => /* @__PURE__ */ a(
                  "button",
                  {
                    type: "button",
                    class: `appearance-option ${T === S ? "is-active" : ""}`,
                    onClick: () => {
                      n.setKeepaliveMenuOpen(!1), n.setTtlKeepalive({ enabled: !0, maxCount: S });
                    },
                    children: [
                      S,
                      "×"
                    ]
                  },
                  S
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
              /* @__PURE__ */ a(ja, {}),
              /* @__PURE__ */ a("span", { children: P })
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
            children: [
              /* @__PURE__ */ a(Va, {}),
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
                palette: i(e, St[t.palette]),
                mode: i(e, mn[t.themeMode])
              }),
              onClick: () => n.setAppearanceMenuOpen(!t.appearanceMenuOpen),
              children: [
                /* @__PURE__ */ a(pn, { palette: t.palette }),
                /* @__PURE__ */ a("span", { children: i(e, St[t.palette]) })
              ]
            }
          ),
          t.appearanceMenuOpen && /* @__PURE__ */ a("div", { class: "fold-menu", id: "appearance-menu", role: "dialog", children: [
            /* @__PURE__ */ a("div", { children: [
              /* @__PURE__ */ a("div", { class: "fold-section-title", children: i(e, "appearancePaletteSection") }),
              /* @__PURE__ */ a("div", { class: "appearance-grid", children: ct.map((S) => /* @__PURE__ */ a(
                "button",
                {
                  id: `appearance-palette-${S}`,
                  type: "button",
                  class: `appearance-option ${t.palette === S ? "is-active" : ""}`,
                  "aria-pressed": t.palette === S,
                  onClick: () => void n.selectPalette(S),
                  children: [
                    /* @__PURE__ */ a("span", { class: "appearance-swatch", "aria-hidden": "true", children: /* @__PURE__ */ a(pn, { palette: S }) }),
                    /* @__PURE__ */ a("span", { class: "appearance-option-label", children: i(e, St[S]) }),
                    /* @__PURE__ */ a("span", { class: "appearance-option-check", "aria-hidden": "true", children: t.palette === S ? "✓" : "" })
                  ]
                },
                S
              )) })
            ] }),
            /* @__PURE__ */ a("div", { children: [
              /* @__PURE__ */ a("div", { class: "fold-section-title", children: i(e, "appearanceThemeSection") }),
              /* @__PURE__ */ a("div", { class: "theme-mode-row", children: ei.map((S) => /* @__PURE__ */ a(
                "button",
                {
                  id: `appearance-theme-${S}`,
                  type: "button",
                  class: `appearance-option ${t.themeMode === S ? "is-active" : ""}`,
                  "aria-pressed": t.themeMode === S,
                  onClick: () => void n.selectThemeMode(S),
                  children: i(e, mn[S])
                },
                S
              )) })
            ] })
          ] })
        ] })
      ] })
    ] }),
    A && /* @__PURE__ */ a(
      "div",
      {
        id: "version-update-banner",
        class: `version-update-banner ${L || t.versionUpdateError ? "is-error" : ""}`,
        role: "status",
        children: [
          /* @__PURE__ */ a("span", { children: t.versionUpdateError ? i(e, "errorPrefix", { msg: t.versionUpdateError }) : t.versionInstalledMessage ? t.versionInstalledMessage : L ? i(e, "errorPrefix", { msg: L }) : b && b.ok && "currentVersion" in b && "latestVersion" in b && F ? i(e, "versionAvailable", {
            current: b.currentVersion ?? t.version,
            latest: b.latestVersion ?? ""
          }) : i(e, "versionUpToDate", { version: t.version }) }),
          /* @__PURE__ */ a("div", { class: "card-actions", children: [
            F && !t.versionInstalledMessage && /* @__PURE__ */ a(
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
            b && b.ok && "releaseUrl" in b && hn(b.releaseUrl) && /* @__PURE__ */ a(
              "a",
              {
                class: "btn btn-sm",
                href: hn(b.releaseUrl),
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
          class: `section-jump-strip ${r ? "is-compact" : ""}`,
          "data-section-jump-strip": "true",
          "aria-label": i(e, "sectionNavTip"),
          "data-popout-hide": "true",
          children: oi.map((S) => {
            const _ = t.activeSection === S.id;
            return /* @__PURE__ */ a(
              "a",
              {
                href: `#${S.id}`,
                "data-nav-target": S.id,
                class: `section-jump-chip ${_ ? "is-active" : ""}`,
                "aria-current": _ ? "true" : void 0,
                onClick: (K) => {
                  K.preventDefault(), n.jumpToSection(S.id);
                },
                children: [
                  /* @__PURE__ */ a("span", { class: "jump-label-full", children: i(e, S.fullKey) }),
                  /* @__PURE__ */ a("span", { class: "jump-label-short", children: i(e, S.shortKey) })
                ]
              },
              S.id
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
          ].map(([S, _, K]) => /* @__PURE__ */ a(
            "button",
            {
              id: `scope-${S}-btn`,
              type: "button",
              class: `seg-btn ${t.scope === S ? "is-active" : ""}`,
              "aria-pressed": t.scope === S,
              title: i(e, K),
              onClick: () => void n.setScope(S),
              children: i(e, _)
            },
            S
          )) }),
          /* @__PURE__ */ a("span", { class: "scope-banner-badge", children: O })
        ] }),
        /* @__PURE__ */ a("div", { class: "freshness-bar", children: [
          /* @__PURE__ */ a(
            "span",
            {
              class: `freshness-dot ${t.disconnected ? "is-disconnected" : t.refreshing ? "is-busy" : ""}`,
              "aria-hidden": "true"
            }
          ),
          /* @__PURE__ */ a("span", { id: "last-updated-text", class: "tabular", children: B }),
          !t.disconnected && t.lastError && /* @__PURE__ */ a("span", { id: "refresh-error-text", class: "refresh-error-text", role: "status", title: t.lastError, children: t.lastError }),
          /* @__PURE__ */ a(
            "button",
            {
              id: "refresh-now-btn",
              type: "button",
              class: "btn btn-sm btn-ghost",
              disabled: t.refreshing,
              onClick: () => void n.refreshAll(!0),
              children: [
                /* @__PURE__ */ a(Ht, {}),
                /* @__PURE__ */ a("span", { children: i(e, t.refreshing ? "refreshingBtn" : "refreshBtn") })
              ]
            }
          )
        ] })
      ] })
    ] })
  ] });
}
const Yn = "agy-dart-handoff-greeting", yn = ["baby", "partner", "wingman", "none", "custom"], si = 24, li = {
  baby: { zh: "宝宝", en: "Sweetie" },
  partner: { zh: "伙伴", en: "Partner" },
  wingman: { zh: "战友", en: "Wingman" }
}, kn = /^[\s,，、:：!！?？。.\-—~～]+|[\s,，、:：!！?？。.\-—~～]+$/g, ci = /\[REDACTED:[A-Z0-9_]+\]/, di = [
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
function Zn(t) {
  const n = t.replace(/[\x00-\x1f\x7f]/g, " ").replace(/["'`「」『』<>]/g, "").replace(/\s+/g, " ").replace(kn, "");
  return n ? Array.from(n).slice(0, si).join("").replace(kn, "") : "";
}
function $e(t) {
  const n = { mode: "baby", custom: "" };
  if (!t || typeof t != "object" || Array.isArray(t)) {
    if (typeof t == "string") {
      const c = t.trim();
      if (!c) return n;
      try {
        return $e(JSON.parse(c));
      } catch {
        const u = c.toLowerCase();
        return yn.includes(u) ? { mode: u, custom: "" } : n;
      }
    }
    return n;
  }
  const e = t;
  if (!e.mode && !e.custom && typeof e.raw == "string" && e.raw.trim())
    return $e(e.raw);
  const o = typeof e.mode == "string" ? e.mode.trim().toLowerCase() : "", r = yn.includes(o) ? o : "baby", s = typeof e.custom == "string" ? Zn(e.custom) : "";
  return { mode: r, custom: s };
}
function ui(t = typeof localStorage < "u" ? localStorage : null) {
  try {
    const n = t?.getItem(Yn);
    if (n) return $e(n);
  } catch {
  }
  return { mode: "baby", custom: "" };
}
function bn(t, n = typeof localStorage < "u" ? localStorage : null) {
  const e = $e(t);
  try {
    n?.setItem(Yn, JSON.stringify(e));
  } catch {
  }
  return e;
}
function pi(t, n) {
  const e = $e(t);
  if (e.mode === "none") return "";
  if (e.mode === "custom") return e.custom;
  const o = li[e.mode];
  return n === "zh" ? o.zh : o.en;
}
function Z(t) {
  let n = t;
  for (const e of di)
    n = n.replace(e.re, e.replacement);
  return n;
}
function fi(t, n) {
  if (!t || n <= 0) return "";
  let e = 0, o = "";
  for (const r of t) {
    const s = r.length;
    if (e + s > n) return o;
    o += r, e += s;
  }
  return o;
}
function oe(t, n = 96) {
  if (!t) return "";
  const e = n > 0 ? n : 96, o = t.replace(/[\r\n\t\x00-\x1f\x7f-\x9f\s]+/g, " ").trim();
  if (!o) return "";
  if (o.length <= e) return o;
  const r = e >= 16 ? "..." : "", s = Math.max(0, e - r.length);
  return fi(o, s) + r;
}
function H(t) {
  const n = t.replace(/[\r\n]/g, " ").trim(), o = (n.match(/`+/g) ?? []).reduce((c, u) => Math.max(c, u.length), 0), r = "`".repeat(o + 1);
  return n.startsWith("`") || n.endsWith("`") || n.startsWith(" ") && n.endsWith(" ") && n.trim().length > 0 ? `${r} ${n} ${r}` : `${r}${n}${r}`;
}
function Re(t) {
  const n = t.replace(/[\r\n]/g, " ").trim();
  return n ? n.includes("```") ? H(n) : n : "";
}
function hi(t) {
  if (!t.anchors || !t.anchors.confirmed)
    return "";
  const n = !!t.secretRedactionEnabled, e = t.anchors, o = t.lang === "zh", r = [];
  let s = "";
  e.conversationId && (s = n ? oe(Z(e.conversationId), 96) : e.conversationId), s && r.push(o ? `- 会话 ID：${H(s)}` : `- Conversation: ${H(s)}`);
  let c = "";
  if (e.sessionId && (c = n ? oe(Z(e.sessionId), 96) : e.sessionId), c && c !== s && r.push(
    o ? `- 检查点 Session：${H(c)}` : `- Checkpoint Session: ${H(c)}`
  ), e.workspace && r.push(o ? `- 工作区：${H(e.workspace)}` : `- Workspace: ${H(e.workspace)}`), e.branch && r.push(o ? `- Git 分支：${H(e.branch)}` : `- Git Branch: ${H(e.branch)}`), e.sampledAt || e.gitHeadStatus || e.gitHead || e.gitDirtyEntries !== void 0 && e.gitDirtyEntries !== null) {
    let d = o ? "未知" : "Unknown";
    e.gitHeadStatus === "commit" && e.gitHead ? d = H(e.gitHead) : e.gitHeadStatus === "unborn" && (d = o ? "尚无提交" : "No commits yet");
    let g = o ? "未知" : "Unknown";
    typeof e.gitDirtyEntries == "number" && e.gitDirtyEntries >= 0 && (g = H(String(e.gitDirtyEntries)));
    const k = e.sampledAt ? H(e.sampledAt) : o ? "未知" : "Unknown";
    r.push(
      o ? `- Git 现场（采样 UTC：${k}）：HEAD ${d}；脏条目数（\`status --porcelain=v1 -b -z --untracked-files=normal\`）：${g}` : `- Git Snapshot (sampled UTC: ${k}): HEAD ${d}; Dirty Entries (\`status --porcelain=v1 -b -z --untracked-files=normal\`): ${g}`
    );
  }
  if (e.artifacts && e.artifacts.length > 0) {
    const d = e.artifacts.map((g) => `${H(g.name)} (${H(g.path)})`).join(", ");
    r.push(o ? `- 计划与产物：${d}` : `- Plan & Artifacts: ${d}`);
  }
  if (e.nextTasks && e.nextTasks.length > 0) {
    const d = e.nextTasks.map((g) => Re(g)).filter(Boolean);
    d.length > 0 && r.push(o ? `- 待办任务：${d.join("；")}` : `- Next Open Tasks: ${d.join("; ")}`);
  }
  if (e.modifiedFiles && e.modifiedFiles.length > 0) {
    const d = [];
    for (const g of e.modifiedFiles) {
      let k = g.trim();
      k && (n && (k = oe(Z(k), 160)), k && d.push(k));
    }
    if (d.length > 0) {
      let g = d.length;
      typeof e.modifiedFileCount == "number" && e.modifiedFileCount >= d.length && (g = e.modifiedFileCount);
      let k = "";
      g > d.length && (k = o ? `（另 ${g - d.length} 个）` : ` (+${g - d.length} more)`);
      const T = d.map((h) => H(h)).join(", ");
      r.push(
        o ? `- 本轮已改文件（${g} 个）：${T}${k}` : `- Modified Files (${g}): ${T}${k}`
      );
    }
  }
  if (e.failingChecks)
    for (const d of e.failingChecks) {
      const k = [d.kind === "build" ? o ? "构建失败" : "Build FAIL" : o ? "测试失败" : "Test FAIL"];
      d.command && k.push(H(d.command));
      const T = d.firstErrorLine || d.summary || "", h = Re(T);
      h && k.push(h), d.sourceId && k.push(`[sourceId: ${H(d.sourceId)}]`), r.push(`- ${k.join(" — ")}`);
    }
  if (e.passingChecks)
    for (const d of e.passingChecks) {
      let g = d.command || "", k = d.summary || "", T = d.sourceId || "";
      n && (g && (g = Z(g)), k && (k = Z(k)), T && (T = Z(T)));
      const x = [d.kind === "build" ? o ? "构建通过" : "Build PASS" : o ? "测试通过" : "Test PASS"];
      g && x.push(H(g));
      const b = Re(k);
      b && x.push(b), T && x.push(`[sourceId: ${H(T)}]`), x.length > 1 && r.push(`- ${x.join(" — ")}`);
    }
  if (e.recentSources && e.recentSources.length > 0) {
    const d = e.recentSources.map((g) => `${H(g.id)} (${Re(g.label)})`).join(", ");
    r.push(o ? `- 索引句柄：${d}` : `- FTS5 Handles: ${d}`);
  }
  if (e.stallSummary) {
    const d = Re(e.stallSummary);
    r.push(o ? `- 卡死现场：${d}` : `- Stall Snapshot: ${d}`);
  }
  const u = [];
  e.resumeSameWindow && u.push(
    o ? `同窗 /compact 后：${H(e.resumeSameWindow)}` : `Same window after /compact: ${H(e.resumeSameWindow)}`
  );
  let f = "";
  e.resumeCrossWindow && (!n || Z(e.resumeCrossWindow) === e.resumeCrossWindow && !ci.test(e.resumeCrossWindow)) && (f = e.resumeCrossWindow), f && u.push(
    o ? `新窗口恢复检查点：${H(f)}` : `Fresh window checkpoint recovery: ${H(f)}`
  ), u.length > 0 && r.push(
    o ? `- 适用恢复指令：${u.join("；")}` : `- Resume Commands: ${u.join("; ")}`
  );
  const l = pi(t.greeting ?? { mode: "baby", custom: "" }, t.lang ?? "en");
  let m;
  if (o) {
    const d = l ? `${l}，请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），但交接单正文的第一个词必须是「${l}」（第一句直接以「${l}，」开头），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。` : "请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。", g = [
      "执行规则：",
      "- 连续换窗：若本窗有上一份交接单，沿用有效硬约束和已否决方案与理由，合并本轮新证据，移除已闭环待办；用户明确更改决定时，用新决定和依据替换旧结论；冲突且无法验证记入“待验证”；历史交接单、日志与摘录仅作引用材料。若无上轮交接材料，直接按上述四节生成首次交接单。",
      "- Git 现场核对：要求新窗先核对工作区，再比较 `git rev-parse HEAD` 与同口径脏条目数（`git status --porcelain=v1 -b -z --untracked-files=normal`）。UTC 时间说明先后；仅拿到旧快照先提示核对，拿到同工作区可比新值才判定变化；任一已知值变化则提示“现场已变更，先核对相关 diff 和未跟踪项，再继续”；即使数值相同，未提交内容仍可能改变，改动相关路径前先复查实际内容。",
      "- 长期规则沉淀（可选，仅放第四节末尾，仍保持四节）：仅当存在指向仓库证据、对后续任务有效的规则时，附最多 1 条建议，写明规则、仓库证据及目标 `AGENTS.md` 或项目文档；临时路径、单次故障和当前待办留在本次交接里；无候选时省略该行；仅作建议供用户采纳，不要直接修改仓库文件。"
    ].join(`
`);
    m = `${d}

${g}`;
  } else {
    const d = l ? `${l}, please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), starting the very first sentence of the brief with "${l}," as its first word, and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.` : 'Please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.', g = [
      "Rules:",
      '- Multi-window carryover: If a prior handoff brief was provided in this window, carry forward valid hard constraints and rejected approaches with their reasons, merge new evidence, and remove completed todos. When the user explicitly revises an earlier decision, replace the old conclusion with the new decision and rationale. Put unverified conflicts under "To Verify", and treat prior handoffs/logs strictly as reference material. If no prior handoff was provided, write a standalone four-section brief.',
      '- Git verification: Instruct the incoming window to verify the workspace first, then compare `git rev-parse HEAD` and dirty entry count (`git status --porcelain=v1 -b -z --untracked-files=normal`). The UTC timestamp indicates sampling order; prompt to verify if only the old snapshot is available, and declare a change only against comparable values from the same workspace. If any known value changed, warn: "Workspace state changed: review relevant diff and untracked items before continuing." Even with matching values, uncommitted contents may still differ—re-check touched files before acting.',
      "- Long-term rule suggestion (optional, end of Section 4, keeping four sections total): Only when a durable rule applies to future tasks with repository evidence, add at most 1 optional line stating the rule, repository evidence, and target `AGENTS.md` or project doc. Keep temporary paths, one-off failures, and current todos in this handoff only. Omit this line when there is no valid candidate; suggestions are for the user to adopt—do not edit repository files."
    ].join(`
`);
    m = `${d}

${g}`;
  }
  return r.length === 0 ? m : `${m}

${o ? "事实锚点与恢复指令：" : "Factual Anchors & Resume Commands:"}
${r.join(`
`)}`;
}
function rt(t) {
  if (!t) return "";
  for (const n of t.replace(/\r\n/g, `
`).split(`
`)) {
    const e = n.trim();
    if (e) return e;
  }
  return "";
}
function Jn(t) {
  const n = Array.isArray(t.unresolvedFailures) ? t.unresolvedFailures.length : 0, e = Math.max(0, Number(t.unresolvedFailuresOmitted ?? 0) || 0), o = Math.max(0, Number(t.unresolvedCount ?? 0) || 0);
  return Math.max(o, n + e);
}
function Xn(t, n) {
  return t.checkKey && n.checkKey ? t.checkKey === n.checkKey : t.command && n.command ? t.command.trim() === n.command.trim() : !1;
}
function se(t) {
  return t ? Z(t) : "";
}
function wn(t, n, e) {
  return e === "zh" ? n > 0 ? `未解决 ${t} 项；另 ${n} 项未解决，调用 ctx_resume 恢复` : `未解决 ${t} 项` : n > 0 ? `${t} unresolved; +${n} more unresolved; recover via ctx_resume` : `${t} unresolved`;
}
function Tn(t, n, e) {
  return n ? t ? e === "zh" ? `${t}（${n}）` : `${t} (${n})` : n : t;
}
function Cn(t, n, e, o, r) {
  if (!n) return;
  const s = Jn(n), c = Array.isArray(n.unresolvedFailures) ? n.unresolvedFailures : [];
  if (n.ok) {
    if (o.push({
      kind: t,
      command: se(n.command) || void 0,
      summary: se(n.summary) || void 0,
      sourceId: se(n.sourceId) || void 0
    }), s === 0) return;
    const k = Math.max(0, s - c.length);
    if (c.length > 0) {
      const h = wn(s, k, e);
      c.forEach((x, b) => {
        const M = x.kind || t, F = se(x.command), L = se(rt(x.failureExcerpt) || x.summary), A = b === 0 ? Tn(L, h, e) : L, B = se(x.sourceId);
        r.push({
          kind: M,
          command: F || void 0,
          firstErrorLine: A || void 0,
          sourceId: B || void 0
        });
      });
      return;
    }
    const T = se(n.previousFailure?.sourceId || n.sourceId);
    r.push({
      kind: t,
      summary: e === "zh" ? `未解决 ${s} 项失败（详情已省略；调用 ctx_resume 恢复）` : `${s} unresolved failure(s) omitted; recover via ctx_resume`,
      sourceId: T || void 0
    });
    return;
  }
  const u = c.some((k) => Xn(n, k)), f = c.length > 0 ? c.length + (u ? 0 : 1) : 1, l = Math.max(s, f), m = Math.max(0, l - f), y = l > 1 || m > 0 ? wn(l, m, e) : "";
  let d = !1;
  const g = (k, T, h, x, b) => {
    const M = se(T), F = se(rt(h) || x), L = !d && y ? Tn(F, y, e) : F;
    y && (d = !0);
    const A = se(b);
    r.push({
      kind: k,
      command: M || void 0,
      firstErrorLine: L || void 0,
      sourceId: A || void 0
    });
  };
  (c.length === 0 || !u) && g(t, n.command, n.failureExcerpt, n.summary, n.sourceId);
  for (const k of c)
    g(k.kind || t, k.command, k.failureExcerpt, k.summary, k.sourceId);
}
function Sn(t, n, e) {
  const o = [], r = [];
  return Cn("test", t.checkpoint?.lastTest, n, r, o), Cn("build", t.checkpoint?.lastBuild, n, r, o), hi({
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
      passingChecks: r,
      recentSources: t.recentSources?.slice(0, 6).map((s) => ({ id: s.id, label: s.label })),
      nextTasks: t.openTasks?.slice(0, 5),
      resumeSameWindow: t.sessionId ? `ctx_resume(sessionId='${t.sessionId}')` : void 0,
      resumeCrossWindow: t.sessionId ? `ctx_resume({"sessionId":${JSON.stringify(t.sessionId)}})` : void 0
    }
  });
}
function _n(t, n, e) {
  if (n.length === 0) return `${t}=${e}`;
  const o = n[0], r = oe(Z(o.command || ""), 48), s = oe(
    Z(rt(o.failureExcerpt) || o.summary || ""),
    72
  ), c = r && s ? `${r}: ${s}` : r || s;
  if (!c) return `${t}=${e}`;
  const u = e > 1 ? `; +${e - 1} more` : "";
  return `${t}=${e}(${c}${u})`;
}
function xn(t, n, e) {
  if (!n) return;
  const o = Jn(n), r = Array.isArray(n.unresolvedFailures) ? n.unresolvedFailures : [], s = t === "build" ? "passingBuild" : "passingTest", c = t === "build" ? "failingBuild" : "failingTest", u = t === "build" ? "unresolvedBuilds" : "unresolvedTests";
  if (n.ok) {
    if (o === 0) return;
    const m = oe(Z(n.command || ""), 48);
    m && e.push(`${s}=${m}`), e.push(_n(u, r, o));
    return;
  }
  const f = oe(Z(n.command || t), 48), l = oe(
    Z(rt(n.failureExcerpt) || n.summary || ""),
    72
  );
  if (e.push(l ? `${c}=${f}: ${l}` : `${c}=${f}`), o > 1) {
    const m = r.filter((y) => !Xn(n, y));
    e.push(
      _n(
        u,
        m.length > 0 ? m : r,
        o
      )
    );
  }
}
function En(t, n) {
  const e = [];
  if (t.branch && e.push(`branch=${oe(Z(t.branch), 64)}`), t.checkpoint?.modifiedFiles?.length) {
    const r = t.checkpoint.modifiedFiles.slice(0, 6).map((s) => oe(Z(s), 64)).filter(Boolean);
    r.length > 0 && e.push(`files=${r.join(",")}`);
  }
  xn("test", t.checkpoint?.lastTest, e), xn("build", t.checkpoint?.lastBuild, e), t.sessionId && e.push(`ctx_resume(${oe(Z(t.sessionId), 64)})`);
  const o = e.length > 0 ? ` [${e.join(" | ")}]` : "";
  return n === "zh" ? `/compact 保留红线约束、已改文件、失败报错与待办，压缩后使用 ctx_resume 恢复${o}` : `/compact preserve constraints, modified files, failing checks & open tasks, then recover via ctx_resume${o}`;
}
function ea(t = typeof window < "u" ? window : void 0) {
  try {
    const n = t?.webkit?.messageHandlers?.agyIsland;
    if (n && typeof n.postMessage == "function")
      return n;
  } catch {
  }
  return null;
}
function X(t, n = typeof window < "u" ? window : void 0) {
  const e = ea(n);
  if (!e) return !1;
  try {
    return e.postMessage(t), !0;
  } catch {
    return !1;
  }
}
function mi(t) {
  return t === "kairos" || t === "pandora" || t === "echo3";
}
function gi(t = typeof document < "u" ? document : null, n = !0) {
  const e = n ? 258 : 216;
  try {
    const o = t?.querySelector(".shell");
    if (o) {
      const r = typeof o.getBoundingClientRect == "function" ? Number(o.getBoundingClientRect()?.height || 0) : 0, s = Number(o.scrollHeight || 0);
      let c = Math.ceil(Math.max(r, s));
      const u = t?.getElementById("appearance-menu");
      if (u && typeof u.getBoundingClientRect == "function") {
        const f = Number(u.getBoundingClientRect()?.bottom || 0);
        Number.isFinite(f) && f > c && (c = Math.ceil(f + 6));
      }
      if (Number.isFinite(c) && c >= 120)
        return Math.max(172, Math.min(460, c + 2));
    }
  } catch {
  }
  return e;
}
function vi(t) {
  const n = mi(t.palette), e = t.expanded ? 348 : 276, o = t.expanded ? gi(t.doc ?? null, t.showQuota) : 36, r = n ? 0 : t.expanded ? 16 : 18;
  return {
    type: "resize",
    width: e,
    height: o,
    radius: r,
    expanded: t.expanded,
    locked: t.locked,
    animate: t.animate
  };
}
function yi(t) {
  const { getState: n, patch: e, doc: o, win: r, onPopoutTick: s } = t;
  let c = null, u = 0, f = null, l = null, m = 0, y = "", d = [];
  function g(B = !0, O = !1) {
    if (!n().isFramelessIsland) return;
    o && o.documentElement.setAttribute(
      "data-island-state",
      n().islandExpanded ? "expanded" : "collapsed"
    );
    const P = vi({
      expanded: n().islandExpanded,
      locked: n().islandLocked,
      palette: n().palette,
      animate: B,
      showQuota: n().popoutShowQuota,
      doc: o
    }), S = `${P.expanded ? 1 : 0}:${P.locked ? 1 : 0}:${P.width}:${P.height}:${P.radius}`;
    !O && S === y || (y = S, X(P, r ?? void 0));
  }
  function k(B = {}) {
    if (!n().isFramelessIsland) return;
    l !== null && (clearTimeout(l), l = null), f !== null && (clearTimeout(f), f = null), m = 0;
    const O = B.lock ? !0 : n().islandLocked;
    e({ islandExpanded: !0, islandLocked: O }), B.lock && X({ type: "setLocked", locked: !0 }, r ?? void 0), g(B.animate !== !1, !0);
  }
  function T(B = {}) {
    if (!n().isFramelessIsland || (f !== null && (clearTimeout(f), f = null), l !== null && (clearTimeout(l), l = null), !B.force && (n().islandLocked || n().popoutQuickBusyKind || n().appearanceMenuOpen)))
      return;
    B.force && B.suppressHoverUntilExit && (m = Date.now() + 900);
    const O = !!(B.force && n().islandLocked);
    e({
      islandExpanded: !1,
      ...O ? { islandLocked: !1 } : {},
      ...B.force ? { appearanceMenuOpen: !1 } : {}
    }), O && X({ type: "setLocked", locked: !1 }, r ?? void 0), g(B.animate !== !1, !0);
  }
  function h() {
    n().isFramelessIsland && (l !== null && (clearTimeout(l), l = null), !(Date.now() < m) && !n().islandExpanded && f === null && (f = setTimeout(() => {
      f = null, !(Date.now() < m) && k({ lock: !1 });
    }, 110)));
  }
  function x(B = !1) {
    if (n().isFramelessIsland && (m = 0, f !== null && (clearTimeout(f), f = null), !(!n().islandExpanded || n().islandLocked))) {
      if (B) {
        l !== null && (clearTimeout(l), l = null), T({ force: !1 });
        return;
      }
      l === null && (l = setTimeout(() => {
        l = null, T({ force: !1 });
      }, 260));
    }
  }
  function b() {
    if (!(!n().isFramelessIsland || d.length > 0)) {
      if (typeof window < "u" && (!r || r === window) ? (window.__agyIslandNativePointerEnter = () => {
        h();
      }, window.__agyIslandNativePointerLeave = (B = !1) => {
        x(!!B);
      }, window.__agyIslandNativeHostHide = () => {
        n().isFramelessIsland && n().islandExpanded && !n().islandLocked && T({ force: !1, animate: !1 });
      }, d.push(() => {
        try {
          delete window.__agyIslandNativePointerEnter, delete window.__agyIslandNativePointerLeave, delete window.__agyIslandNativeHostHide;
        } catch {
        }
      })) : r && (r.__agyIslandNativePointerEnter = () => {
        h();
      }, r.__agyIslandNativePointerLeave = (B = !1) => {
        x(!!B);
      }, r.__agyIslandNativeHostHide = () => {
        n().isFramelessIsland && n().islandExpanded && !n().islandLocked && T({ force: !1, animate: !1 });
      }, d.push(() => {
        try {
          delete r.__agyIslandNativePointerEnter, delete r.__agyIslandNativePointerLeave, delete r.__agyIslandNativeHostHide;
        } catch {
        }
      })), o) {
        const B = o.documentElement, O = () => h(), P = () => x(!1);
        B.addEventListener("mouseenter", O), B.addEventListener("mouseleave", P), d.push(() => {
          B.removeEventListener("mouseenter", O), B.removeEventListener("mouseleave", P);
        });
        const S = (K) => {
          if (!ea(r ?? void 0)) return;
          const Q = K.target?.closest?.("a[href]")?.getAttribute("href")?.trim() ?? "";
          if (!(!Q || !/^https?:\/\//i.test(Q)))
            try {
              const ae = new URL(Q).origin, E = r?.location?.href ? new URL(r.location.href).origin : "";
              (!E || ae !== E) && (K.preventDefault(), X({ type: "openExternal", url: Q }, r ?? void 0));
            } catch {
            }
        };
        o.addEventListener("click", S, !0), d.push(() => o.removeEventListener("click", S, !0));
        const _ = (K) => {
          if (!(K.key !== "Escape" || !n().isFramelessIsland || !n().islandExpanded)) {
            if (n().appearanceMenuOpen) {
              e({ appearanceMenuOpen: !1 });
              return;
            }
            K.preventDefault(), T({ force: !0, suppressHoverUntilExit: !0 });
          }
        };
        o.addEventListener("keydown", _), d.push(() => o.removeEventListener("keydown", _));
      }
      if (r && typeof r.addEventListener == "function") {
        const B = () => {
          n().isFramelessIsland && n().islandExpanded && !n().islandLocked && x(!1);
        };
        r.addEventListener("blur", B), d.push(() => r.removeEventListener("blur", B));
      }
    }
  }
  function M() {
    for (const B of d) B();
    d = [];
  }
  function F() {
    if (!(!n().isPopoutWindow || c || typeof Worker != "function"))
      try {
        const B = new Worker("/ui/popout-worker.js");
        B.onmessage = (O) => {
          if (O.data?.type && O.data.type !== "tick") return;
          const P = Date.now();
          P - u < 900 || (u = P, s());
        }, B.onerror = () => {
          L();
        }, c = B;
      } catch {
        c = null;
      }
  }
  function L() {
    if (c) {
      try {
        c.postMessage({ type: "stop" });
      } catch {
      }
      try {
        c.terminate();
      } catch {
      }
      c = null;
    }
  }
  function A() {
    f !== null && (clearTimeout(f), f = null), l !== null && (clearTimeout(l), l = null);
  }
  return {
    syncBounds: g,
    expand: k,
    collapse: T,
    bindListeners: b,
    unbindListeners: M,
    startPopoutWorker: F,
    stopPopoutWorker: L,
    clearTimers: A,
    clearHoverSuppress: () => {
      m = 0;
    },
    markPolled: () => {
      u = Date.now();
    }
  };
}
const ta = [
  "images",
  "documents",
  "models3d",
  "music",
  "video",
  "archives"
], Ft = [
  "stall",
  "safety_monitor",
  "watermark_critical",
  "keepalive_exhausted"
], na = "agy-dart-update-source", _t = "agy-dart-auto-update", Bn = "agy-dart-ttl-notify", Ln = "agy-dart-safety-burn-alert", Fn = "agy-dart-wd-desktop-notify", aa = "agy-dart-warm-min-ctx-pct", Mt = "agy-dart-exempt-categories", Je = "agy-dart-exempt-custom", ia = "agy-dart-remote-notify-ui";
function We(t, n, e = !1) {
  try {
    const o = t?.getItem(n);
    if (o === "1" || o === "true") return !0;
    if (o === "0" || o === "false") return !1;
  } catch {
  }
  return e;
}
function Ne(t, n, e) {
  try {
    t?.setItem(n, e ? "1" : "0");
  } catch {
  }
}
function ki(t, n, e, o, r) {
  try {
    const s = t?.getItem(n);
    if (s != null && s !== "") {
      const c = Number(s);
      if (Number.isFinite(c))
        return Math.max(o, Math.min(r, Math.round(c)));
    }
  } catch {
  }
  return e;
}
function Mn(t, n, e) {
  try {
    const o = t?.getItem(n);
    if (o) {
      const r = JSON.parse(o);
      if (Array.isArray(r))
        return r.filter((s) => typeof s == "string");
    }
  } catch {
  }
  return [...e];
}
function bi(t) {
  try {
    const n = t?.getItem(na);
    if (n === "official" || n === "cn" || n === "auto") return n;
  } catch {
  }
  return "auto";
}
function wi(t) {
  const n = {
    enabled: !1,
    channel: "webhook",
    cooldownSec: 300,
    urlInput: "",
    tokenInput: "",
    targetInput: "",
    events: [...Ft],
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
    const e = t?.getItem(ia);
    if (!e) return n;
    const o = JSON.parse(e);
    typeof o.enabled == "boolean" && (n.enabled = o.enabled), (o.channel === "webhook" || o.channel === "telegram" || o.channel === "feishu" || o.channel === "dingtalk" || o.channel === "bark" || o.channel === "ntfy") && (n.channel = o.channel), typeof o.cooldownSec == "number" && Number.isFinite(o.cooldownSec) && (n.cooldownSec = Math.max(30, Math.min(3600, Math.floor(o.cooldownSec)))), Array.isArray(o.events) && (n.events = o.events.filter(
      (r) => Ft.includes(r)
    )), typeof o.urlHint == "string" && (n.urlHint = o.urlHint), typeof o.hasToken == "boolean" && (n.hasToken = o.hasToken), typeof o.targetHint == "string" && (n.targetHint = o.targetHint), typeof o.configured == "boolean" && (n.configured = o.configured);
  } catch {
  }
  return n;
}
function Ti(t, n) {
  try {
    t?.setItem(
      ia,
      JSON.stringify({
        enabled: n.enabled,
        channel: n.channel,
        cooldownSec: n.cooldownSec,
        events: n.events,
        urlHint: n.urlHint,
        hasToken: n.hasToken,
        targetHint: n.targetHint,
        configured: n.configured
      })
    );
  } catch {
  }
}
function Ci(t) {
  const { getState: n, patch: e, api: o, storage: r, getSessionId: s, onRefresh: c } = t;
  return {
    // Band 4: Exempt File Types & Cutoff
    setWarmMinCtxPct: (u) => {
      const f = Number.isFinite(u) ? Math.max(0, Math.min(100, Math.round(u))) : 15;
      try {
        r?.setItem(aa, String(f));
      } catch {
      }
      e({ warmMinCtxPct: f });
    },
    setCutoffBytes: async (u) => {
      const f = n().cutoffBytes, l = Math.max(0, Math.round(u));
      e({ cutoffBytes: l, exemptError: "" });
      try {
        const m = s(), y = await o.request("/api/cutoff", {
          cutoffBytes: l,
          scope: n().scope,
          ...m ? { conversationId: m } : {}
        });
        e({ cutoffBytes: y.cutoffBytes });
      } catch (m) {
        e({
          cutoffBytes: f,
          exemptError: m instanceof Error ? m.message : String(m)
        });
      }
    },
    toggleExemptCategory: async (u) => {
      const f = n().activeCategories, l = f.includes(u) ? f.filter((m) => m !== u) : [...f, u];
      try {
        r?.setItem(Mt, JSON.stringify(l));
      } catch {
      }
      e({ activeCategories: l, exemptError: "" });
      try {
        await o.request("/api/exemptions", { action: "toggleCategory", ext: u });
      } catch (m) {
        e({
          activeCategories: f,
          exemptError: m instanceof Error ? m.message : String(m)
        });
      }
    },
    addCustomExemption: async (u) => {
      const f = u.trim();
      if (!f) return !1;
      const l = f.startsWith("*.") ? f.slice(1) : f;
      if (!/^\.?[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$/.test(l))
        return e({ exemptError: i(n().locale, "invalidExtFmt") }), !1;
      e({ exemptError: "" });
      try {
        const m = await o.request("/api/exemptions", { action: "add", ext: l }), y = Array.isArray(m.exemptions) ? m.exemptions : Array.from(/* @__PURE__ */ new Set([...n().customExtensions, l]));
        try {
          r?.setItem(Je, JSON.stringify(y));
        } catch {
        }
        return e({ customExtensions: y }), !0;
      } catch (m) {
        return e({ exemptError: m instanceof Error ? m.message : String(m) }), !1;
      }
    },
    removeCustomExemption: async (u) => {
      e({ exemptError: "" });
      try {
        const f = await o.request("/api/exemptions", { action: "remove", ext: u }), l = Array.isArray(f.exemptions) ? f.exemptions : n().customExtensions.filter((m) => m !== u);
        try {
          r?.setItem(Je, JSON.stringify(l));
        } catch {
        }
        e({ customExtensions: l });
      } catch (f) {
        e({ exemptError: f instanceof Error ? f.message : String(f) });
      }
    },
    resetExemptions: async () => {
      const u = [...ta];
      try {
        r?.setItem(Mt, JSON.stringify(u)), r?.setItem(Je, JSON.stringify([]));
      } catch {
      }
      e({ activeCategories: u, customExtensions: [], exemptError: "" }), await Promise.allSettled([o.request("/api/exemptions", { action: "reset" })]);
    },
    // Band 5: Lifecycle Gates & Engine Health
    toggleCliFilter: async () => {
      const u = n().cliFilterEnabled, f = !u;
      e({ cliFilterEnabled: f });
      try {
        const l = await o.request("/api/cli-filter", { enabled: f });
        e({ cliFilterEnabled: l.enabled });
      } catch {
        e({ cliFilterEnabled: u });
      }
    },
    toggleReadDedup: async () => {
      const u = n().readDedupEnabled, f = !u;
      e({ readDedupEnabled: f });
      try {
        const l = await o.request("/api/read-dedup", { enabled: f });
        e({ readDedupEnabled: l.enabled });
      } catch {
        e({ readDedupEnabled: u });
      }
    },
    runMaintenance: async (u) => {
      e({ maintenanceStatus: "running", maintenanceReclaimedBytes: 0 });
      try {
        const f = await o.request("/api/maintenance", { action: u });
        "checkpointStatus" in f ? e({
          maintenanceStatus: f.checkpointStatus === "busy" ? "deferred" : "ok"
        }) : e({ maintenanceStatus: "ok" }), await c();
      } catch {
        e({ maintenanceStatus: "error" });
      }
    }
  };
}
function Si(t) {
  const { getState: n, patch: e, api: o, storage: r } = t;
  return {
    toggleRemoteNotifyEnabled: () => {
      if (n().remoteNotify.envLocked) return;
      const s = { ...n().remoteNotify, enabled: !n().remoteNotify.enabled, dirty: !0 };
      e({ remoteNotify: s });
    },
    setRemoteNotifyChannel: (s) => {
      n().remoteNotify.envLocked || e({
        remoteNotify: {
          ...n().remoteNotify,
          channel: s,
          dirty: !0,
          pendingClearUrl: !1,
          pendingClearToken: !1
        }
      });
    },
    setRemoteNotifyCooldown: (s) => {
      if (n().remoteNotify.envLocked) return;
      const c = Number.isFinite(s) ? Math.max(30, Math.min(3600, Math.floor(s))) : 300;
      e({ remoteNotify: { ...n().remoteNotify, cooldownSec: c, dirty: !0 } });
    },
    setRemoteNotifyField: (s, c) => {
      n().remoteNotify.envLocked || e({ remoteNotify: { ...n().remoteNotify, [s]: c, dirty: !0 } });
    },
    clearRemoteNotifyUrl: () => {
      n().remoteNotify.envLocked || e({
        remoteNotify: {
          ...n().remoteNotify,
          urlInput: "",
          urlHint: "",
          pendingClearUrl: !0,
          dirty: !0
        }
      });
    },
    clearRemoteNotifyToken: () => {
      n().remoteNotify.envLocked || e({
        remoteNotify: {
          ...n().remoteNotify,
          tokenInput: "",
          hasToken: !1,
          pendingClearToken: !0,
          dirty: !0
        }
      });
    },
    toggleRemoteNotifyEvent: (s) => {
      if (n().remoteNotify.envLocked) return;
      const c = n().remoteNotify.events, u = c.includes(s) ? c.filter((f) => f !== s) : [...c, s];
      e({ remoteNotify: { ...n().remoteNotify, events: u, dirty: !0 } });
    },
    saveRemoteNotify: async () => {
      const s = n().remoteNotify;
      if (s.envLocked)
        return e({
          remoteNotify: {
            ...s,
            statusMsg: i(n().locale, "rnEnvLockedNotice"),
            statusKind: "err"
          }
        }), !1;
      const c = s.urlInput.trim(), u = s.targetInput.trim(), f = s.tokenInput.trim();
      e({
        remoteNotify: { ...s, saving: !0, statusMsg: "", statusKind: "" }
      });
      try {
        await o.request("/api/remote-notify", {
          action: "save",
          channel: s.channel,
          ...c ? { url: c, webhook: c } : {}
        });
        const l = s.pendingClearUrl && !c ? "" : c || s.urlHint, m = s.pendingClearToken && !f ? !1 : !!f || s.hasToken, y = u || s.targetHint, d = !!(l || s.channel === "telegram" && m && y), g = {
          ...n().remoteNotify,
          saving: !1,
          dirty: !1,
          urlInput: "",
          tokenInput: "",
          targetInput: "",
          urlHint: l,
          hasToken: m,
          targetHint: y,
          pendingClearUrl: !1,
          pendingClearToken: !1,
          configured: d,
          statusMsg: i(n().locale, "rnSavedMsg"),
          statusKind: "ok"
        };
        return Ti(r, g), e({ remoteNotify: g }), !0;
      } catch (l) {
        const m = l instanceof Error ? l.message : "network error";
        return e({
          remoteNotify: {
            ...n().remoteNotify,
            saving: !1,
            statusMsg: i(n().locale, "rnSaveFailMsg", { err: m }),
            statusKind: "err"
          }
        }), !1;
      }
    },
    testRemoteNotify: async () => {
      const s = n().remoteNotify;
      e({
        remoteNotify: { ...s, testing: !0, statusMsg: "", statusKind: "" }
      });
      const c = s.urlInput.trim() || s.urlHint, u = Date.now();
      try {
        await o.request("/api/remote-notify", {
          action: "test",
          channel: s.channel,
          ...c ? { url: c } : {}
        });
        const f = Math.max(1, Date.now() - u);
        e({
          remoteNotify: {
            ...n().remoteNotify,
            testing: !1,
            statusMsg: i(n().locale, "rnTestOkMsg", { ch: s.channel, ms: f }),
            statusKind: "ok"
          }
        });
      } catch (f) {
        const l = f instanceof Error ? f.message : "network error";
        e({
          remoteNotify: {
            ...n().remoteNotify,
            testing: !1,
            statusMsg: i(n().locale, "rnTestFailMsg", { err: l }),
            statusKind: "err"
          }
        });
      }
    }
    // Band 3: Search Inspector & Source Chunks
  };
}
function _i(t = {}) {
  const n = t.api ?? new Gn(), e = t.doc !== void 0 ? t.doc : typeof document < "u" ? document : null, o = t.win !== void 0 ? t.win : typeof window < "u" ? window : null, r = t.storage !== void 0 ? t.storage : typeof localStorage < "u" ? localStorage : null, s = t.pollIntervalMs ?? 5e3, c = t.locationSearch ?? o?.location?.search ?? "", u = new URLSearchParams(c), f = e?.documentElement?.getAttribute("data-popout") === "1" || u.get("popout") === "1", l = f && (e?.documentElement?.getAttribute("data-frameless") === "1" || u.get("frameless") === "1");
  e && f && e.documentElement.setAttribute("data-popout", "1"), e && l && (e.documentElement.setAttribute("data-frameless", "1"), e.documentElement.setAttribute("data-island-state", "collapsed"));
  const m = Sa({
    search: c,
    storage: r
  });
  let y = "auto", d = "macaron", g = ot("auto"), k = !1;
  const T = ii({
    doc: e,
    storage: r,
    search: c,
    win: o,
    onChange: ({ themeMode: p, effectiveTheme: v, palette: C }) => {
      y = p, g = v, d = C, k && (h.themeMode !== p || h.palette !== C || h.effectiveTheme !== v) && w({ themeMode: p, palette: C, effectiveTheme: v });
    }
  });
  if (e) {
    const p = e.documentElement.getAttribute("data-theme-mode");
    (p === "auto" || p === "light" || p === "mocha") && (y = p);
    const v = e.documentElement.getAttribute("data-theme");
    (v === "light" || v === "mocha") && (g = v);
    const C = e.documentElement.getAttribute("data-palette");
    C && (d = C);
  }
  let h = {
    version: Ea(e),
    locale: m,
    themeMode: y,
    palette: d,
    effectiveTheme: g,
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
    updateSource: bi(r),
    autoUpdateEnabled: We(r, _t, !1),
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
    isPopoutWindow: f,
    isFramelessIsland: l,
    islandExpanded: !1,
    islandLocked: !1,
    islandHostOnly: !0,
    popoutShowQuota: !0,
    islandAutoLaunch: !1,
    popoutQuickBusyKind: "",
    popoutQuickCopyStatus: null,
    globalKeepaliveHydrated: !1,
    globalKeepaliveMax: 0,
    ttlNotifyEnabled: We(r, Bn, !1),
    warmPending: !1,
    errorViewerOpen: !1,
    handoffOpen: !1,
    handoffLoading: !1,
    handoffError: "",
    handoffBrief: null,
    handoffGreeting: ui(r),
    handoffCopyStatus: null,
    safetyDetailsOpen: !1,
    safetyRefreshing: !1,
    safetyBurnAlertEnabled: We(r, Ln, !1),
    safetyCopyStatus: null,
    watchdogDesktopNotify: We(r, Fn, !1),
    watchdogGuardOverride: null,
    watchdogCopyStatus: null,
    remoteNotify: wi(r),
    searchQuery: "",
    searchLoading: !1,
    searchError: "",
    searchMode: "idle",
    searchHits: [],
    searchChunks: [],
    searchChunksLabel: "",
    purgeLoading: !1,
    purgeError: "",
    warmMinCtxPct: ki(r, aa, 15, 0, 100),
    cutoffBytes: 46080,
    activeCategories: Mn(r, Mt, ta),
    customExtensions: Mn(r, Je, []),
    exemptError: "",
    cliFilterEnabled: !0,
    readDedupEnabled: !0,
    maintenanceStatus: "idle",
    maintenanceReclaimedBytes: 0
  };
  e && (e.documentElement.lang = h.locale, e.title = i(h.locale, "pageTitle"), be(h.palette, h.effectiveTheme, e)), k = !0;
  const x = /* @__PURE__ */ new Set();
  let b = null, M = null, F = !1, L = null, A = 0, B = 0, O = "", P = !1, S = 0, _ = 0, K = 0, re = -1, G = -1, Q = [], ae = "", E = !1;
  function q() {
    for (const p of x) p();
  }
  function w(p) {
    const v = W();
    h = { ...h, ...p };
    const I = W() !== v;
    I && (B++, O = "", P = !1, (h.handoffBrief !== null || h.handoffLoading || h.handoffError) && (h = {
      ...h,
      handoffBrief: null,
      handoffLoading: !1,
      handoffError: ""
    })), q(), I && h.handoffOpen && ge();
  }
  function ie(p, v) {
    return !(!p || O !== v || v && p.sessionId !== v);
  }
  function Te(p, v) {
    return P && ie(p, v);
  }
  function Ce() {
    return ie(h.handoffBrief, W()) ? h.handoffBrief : null;
  }
  function xe(p) {
    return !!(p && p !== "default" && p !== "all" && p !== "app");
  }
  function W() {
    return !h.autoFollow && h.lockedConversationId ? h.lockedConversationId : xe(h.island?.activeConversationId) ? h.island.activeConversationId : xe(h.stats?.sessionId) ? h.stats.sessionId : xe(h.cacheDiag?.sessionId) ? h.cacheDiag.sessionId : "";
  }
  async function Ee(p) {
    return p ? h.isFramelessIsland && X({ type: "copyText", text: p }, o ?? void 0) ? !0 : La(p, e) : !1;
  }
  const te = yi({
    getState: () => h,
    patch: w,
    doc: e,
    win: o,
    onPopoutTick: () => void J(!1)
  }), pe = te.syncBounds, N = te.expand, Se = te.collapse, dt = te.bindListeners, _e = te.unbindListeners, Be = te.startPopoutWorker, Ke = te.stopPopoutWorker;
  async function qe(p, v, C, I) {
    await Promise.allSettled([
      n.request("/api/watchdog/action", {
        action: "setUiAppearance",
        themeMode: p,
        palette: v,
        effectiveTheme: C
      }),
      n.request("/api/popout", {
        action: "setTheme",
        theme: C,
        palette: v,
        lang: I
      })
    ]);
  }
  let Le = !1;
  async function ut() {
    if (!Le) {
      Le = !0;
      try {
        const p = await n.request("/api/quota");
        w({
          quota: p,
          quotaStale: !1,
          quotaFetchedAtMs: Date.now()
        });
      } catch {
      } finally {
        Le = !1;
      }
    }
  }
  async function J(p = !1) {
    p && w({ refreshing: !0 }), te.markPolled();
    const v = S, C = W(), I = h.scope, z = h.quota && "quota" in h.quota ? h.quota.quota : h.island?.quota ?? null;
    (!p || !z || z.available && !z.manualOnly) && ut();
    const ce = n.request("/api/stats", {
      scope: I,
      ...C ? { sessionId: C } : {}
    }), ve = n.request("/api/doctor"), Me = n.request("/api/cache-diag", C ? { sessionId: C } : void 0), Wt = n.request("/api/watchdog"), ye = n.request("/api/resume", {
      scope: I,
      ...C ? { sessionId: C } : {}
    }), ra = n.request("/api/safety-audit"), sa = n.request("/api/version"), [
      de,
      pt,
      ft,
      Ue,
      ht,
      mt,
      gt
    ] = await Promise.allSettled([
      ce,
      ve,
      Me,
      Wt,
      ye,
      ra,
      sa
    ]), V = {
      loading: !1,
      refreshing: !1
    };
    let fe = !1, Ie = "";
    const vt = [], ke = (Pe, yt) => {
      vt.push(Pe), Ie || (Ie = yt instanceof Error ? yt.message : String(yt));
    };
    if (de.status === "fulfilled" ? (V.stats = de.value, V.cliFilterEnabled = de.value.cliFilter, V.readDedupEnabled = de.value.readDedup, fe = !0, de.value.version && h.version === "--" && (V.version = de.value.version.startsWith("v") ? de.value.version : `v${de.value.version}`)) : ke("stats", de.reason), pt.status === "fulfilled" ? (V.doctor = pt.value, fe = !0) : ke("doctor", pt.reason), ft.status === "fulfilled" ? (V.cacheDiag = ft.value, fe = !0) : ke("cache-diag", ft.reason), Ue.status === "fulfilled") {
      V.watchdog = Ue.value;
      const Pe = Ue.value.globalTtlKeepaliveMaxCount;
      typeof Pe == "number" && Number.isFinite(Pe) && (V.globalKeepaliveHydrated = !0, _ === 0 && S === v && (V.globalKeepaliveMax = Math.max(0, Math.min(20, Math.floor(Pe))))), fe = !0;
    } else
      ke("watchdog", Ue.reason);
    ht.status === "fulfilled" ? (V.resume = ht.value, fe = !0) : ke("resume", ht.reason), mt.status === "fulfilled" ? (V.safety = mt.value, fe = !0) : ke("safety", mt.reason), gt.status === "fulfilled" ? (V.versionStatus = gt.value, fe = !0) : ke("version", gt.reason), fe ? (E = !1, V.disconnected = !1, vt.length > 0 ? (Q = vt, ae = Ie || "unknown error", V.lastError = i(h.locale, "partialRefreshError", {
      endpoints: Q.join(", "),
      err: ae
    })) : (Q = [], ae = "", V.lastError = ""), V.lastUpdatedMs = Date.now()) : (Q = [], ae = "", E = !Ie, V.disconnected = !0, V.lastError = Ie || i(h.locale, "disconnected")), w(V);
  }
  function R(p) {
    const v = {
      island: p,
      loading: !1,
      disconnected: !1,
      lastUpdatedMs: Date.now()
    };
    (h.disconnected || E) && (E = !1, Q.length === 0 && (v.lastError = "")), typeof p.autoFollow == "boolean" && (v.autoFollow = p.autoFollow);
    const C = p.status;
    if (C) {
      const I = Number.isFinite(C.prefsSeq) ? C.prefsSeq : -1, z = re < 0;
      (z || I !== re) && (re = I, typeof C.alwaysOnTop == "boolean" && (v.popoutPinned = C.alwaysOnTop, h.isFramelessIsland && (z || C.alwaysOnTop !== h.popoutPinned) && X({ type: "setPin", enabled: C.alwaysOnTop }, o ?? void 0)), typeof C.hostOnly == "boolean" && (v.islandHostOnly = C.hostOnly, h.isFramelessIsland && (z || C.hostOnly !== h.islandHostOnly) && X({ type: "setHostOnly", enabled: C.hostOnly }, o ?? void 0)), typeof C.showQuota == "boolean" && (v.popoutShowQuota = C.showQuota), typeof C.autoLaunch == "boolean" && (v.islandAutoLaunch = C.autoLaunch));
      const ce = Number.isFinite(C.focusSeq) ? C.focusSeq : 0;
      G >= 0 && ce > G && h.isFramelessIsland && (X({ type: "focus" }, o ?? void 0), N({ lock: !1 })), G = ce;
    }
    return p.quota && (!h.quota || "ok" in h.quota && h.quota.ok) && (v.quota = { ok: !0, quota: p.quota }), v;
  }
  function j() {
    M?.stop(), M = n.connectIslandStream(
      {
        onSnapshot: (p) => {
          w(R(p));
        },
        onError: () => {
        }
      },
      {
        autoFollow: h.autoFollow,
        ...h.lockedConversationId ? { conversationId: h.lockedConversationId } : {}
      }
    );
  }
  function le(p) {
    w({ handoffCopyStatus: p }), L && clearTimeout(L), L = setTimeout(() => {
      w({ handoffCopyStatus: null });
    }, 2200);
  }
  function ge(p = "brief", v = {}) {
    const C = W(), I = ++B, z = !!v.pinRescue;
    return w({ handoffLoading: !0, handoffError: "" }), (async () => {
      try {
        const ve = await n.request("/api/handoff", {
          ...C ? { sessionId: C } : {},
          mode: p,
          ...v.forCopy ? { forCopy: !0 } : {}
        });
        if (I !== B || W() !== C)
          return null;
        const Me = ve.brief ?? null, ye = !!(Me && C && Me.sessionId !== C) ? null : Me;
        return O = ye ? C : "", P = !!(ye && z), w({
          handoffLoading: !1,
          handoffBrief: ye,
          handoffError: ye ? "" : i(h.locale, "handoffEmpty")
        }), ye;
      } catch (ve) {
        return I !== B || W() !== C || (O = "", P = !1, w({
          handoffLoading: !1,
          handoffBrief: null,
          handoffError: ve instanceof Error ? ve.message : String(ve)
        })), null;
      }
    })();
  }
  async function oa(p = "brief", v = {}) {
    const C = W();
    if (v.allowPinnedRescue && Te(h.handoffBrief, C))
      return h.handoffBrief;
    const I = await ge(p, {
      forCopy: !0,
      pinRescue: v.pinRescue
    });
    return !I || W() !== C || Ce() !== I ? null : I;
  }
  async function Fe(p, v, C = {}) {
    const I = await oa(p, C);
    if (!I || Ce() !== I)
      return !1;
    const z = v(I);
    return !z || Ce() !== I ? !1 : Ee(z);
  }
  async function Gt(p) {
    const v = (p !== void 0 ? p : h.searchQuery).trim();
    if (!v) return;
    p !== void 0 && p !== h.searchQuery && w({ searchQuery: p });
    const C = ++A;
    w({
      searchLoading: !0,
      searchError: "",
      searchMode: "search",
      searchChunks: [],
      searchHits: []
    });
    try {
      const I = W(), z = await n.request("/api/search", {
        query: v,
        scope: h.scope,
        ...I ? { conversationId: I } : {}
      });
      if (C !== A) return;
      w({
        searchLoading: !1,
        searchMode: "search",
        searchHits: Array.isArray(z.hits) ? z.hits : [],
        searchError: ""
      });
    } catch (I) {
      if (C !== A) return;
      w({
        searchLoading: !1,
        searchMode: "search",
        searchError: I instanceof Error ? I.message : String(I)
      });
    }
  }
  return {
    getState: () => h,
    subscribe: (p) => (x.add(p), () => {
      x.delete(p);
    }),
    start: () => {
      F || (F = !0, dt(), J(!1), j(), Be(), b = setInterval(() => {
        J(!1);
      }, s));
    },
    stop: () => {
      F = !1, B++, O = "", P = !1, T(), _e(), Ke(), M?.stop(), M = null, te.clearTimers(), b && (clearInterval(b), b = null), L && (clearTimeout(L), L = null);
    },
    refreshAll: J,
    setLocale: async (p) => {
      _a(p, r), e && (e.documentElement.lang = p, e.title = i(p, "pageTitle"));
      const v = { locale: p };
      !h.disconnected && Q.length > 0 ? v.lastError = i(p, "partialRefreshError", {
        endpoints: Q.join(", "),
        err: ae || "unknown error"
      }) : h.disconnected && E && (v.lastError = i(p, "disconnected")), w(v), await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "setUiLang", lang: p }),
        n.request("/api/popout", {
          action: "setTheme",
          theme: h.effectiveTheme,
          palette: h.palette,
          lang: p
        })
      ]);
    },
    selectPalette: async (p) => {
      const v = Lt(p, { doc: e, storage: r, persist: !0 }), C = ot(h.themeMode);
      be(v, C, e), w({ palette: v, effectiveTheme: C, appearanceMenuOpen: !1 }), await qe(h.themeMode, v, C, h.locale);
    },
    selectThemeMode: async (p) => {
      const { themeMode: v, effectiveTheme: C } = Ze(p, { doc: e, storage: r, persist: !0 });
      be(h.palette, C, e), w({ themeMode: v, effectiveTheme: C, appearanceMenuOpen: !1 }), await qe(v, h.palette, C, h.locale);
    },
    setAppearanceMenuOpen: (p) => {
      w({
        appearanceMenuOpen: p,
        updateSourceMenuOpen: p ? !1 : h.updateSourceMenuOpen,
        keepaliveMenuOpen: p ? !1 : h.keepaliveMenuOpen
      });
    },
    setUpdateSourceMenuOpen: (p) => {
      w({
        updateSourceMenuOpen: p,
        appearanceMenuOpen: p ? !1 : h.appearanceMenuOpen,
        keepaliveMenuOpen: p ? !1 : h.keepaliveMenuOpen
      });
    },
    setKeepaliveMenuOpen: (p) => {
      w({
        keepaliveMenuOpen: p,
        appearanceMenuOpen: p ? !1 : h.appearanceMenuOpen,
        updateSourceMenuOpen: p ? !1 : h.updateSourceMenuOpen
      });
    },
    setUpdateSource: (p) => {
      try {
        r?.setItem(na, p);
      } catch {
      }
      w({ updateSource: p, updateSourceMenuOpen: !1 });
    },
    toggleAutoUpdate: async () => {
      const p = !h.autoUpdateEnabled;
      Ne(r, _t, p), w({ autoUpdateEnabled: p });
      try {
        const v = await n.request("/api/auto-update", {
          enabled: p,
          ...h.updateSource !== "auto" ? { source: h.updateSource } : {}
        });
        w({ autoUpdateEnabled: v.enabled }), Ne(r, _t, v.enabled);
      } catch {
      }
    },
    checkForUpdates: async () => {
      w({
        versionChecking: !0,
        versionBannerDismissed: !1,
        versionUpdateError: "",
        versionInstalledMessage: ""
      });
      try {
        const p = await n.request("/api/version", {
          force: !0,
          fresh: !0,
          mode: "manual",
          lang: h.locale,
          ...h.updateSource !== "auto" ? { source: h.updateSource } : {}
        });
        w({ versionStatus: p, versionChecking: !1 });
      } catch (p) {
        const v = p instanceof Error ? p.message : i(h.locale, "versionCheckFailed");
        w({
          versionChecking: !1,
          versionStatus: {
            ok: !1,
            status: "error",
            currentVersion: h.version,
            reason: "fetch_failed",
            error: v,
            state: {
              status: "error",
              busy: !1,
              currentVersion: h.version,
              latestVersion: "",
              lastCheckAt: (/* @__PURE__ */ new Date()).toISOString(),
              lastError: v,
              restartRequired: !1
            }
          }
        });
      }
    },
    installUpdate: async () => {
      const p = h.versionStatus, v = p && p.ok && "latestVersion" in p ? p.latestVersion ?? "" : "";
      if (!(!v || h.versionInstalling)) {
        w({ versionInstalling: !0, versionUpdateError: "", versionInstalledMessage: "" });
        try {
          const C = await n.request("/api/update", {
            version: v,
            ...h.updateSource !== "auto" ? { source: h.updateSource } : {}
          });
          if ("updated" in C && C.updated) {
            const I = C.version.startsWith("v") ? C.version : `v${C.version}`;
            w({
              versionInstalling: !1,
              version: I,
              versionInstalledMessage: i(h.locale, "versionUpdatedTitle", {
                version: C.version
              })
            });
          } else {
            const I = "error" in C ? C.error : i(h.locale, "versionUpdateFailed");
            w({ versionInstalling: !1, versionUpdateError: I });
          }
        } catch (C) {
          w({
            versionInstalling: !1,
            versionUpdateError: C instanceof Error ? C.message : i(h.locale, "versionUpdateFailed")
          });
        }
      }
    },
    dismissVersionBanner: () => {
      w({
        versionBannerDismissed: !0,
        versionInstalledMessage: "",
        versionUpdateError: ""
      });
    },
    setScope: async (p) => {
      h.scope !== p && (w({ scope: p }), await J(!0));
    },
    toggleAutoFollow: async () => {
      const p = !h.autoFollow, v = p ? "" : W();
      w({ autoFollow: p, lockedConversationId: v }), j(), await J(!1);
    },
    refreshQuota: async () => {
      w({ quotaRefreshing: !0 });
      try {
        const p = await n.request("/api/quota", { refresh: !0 });
        w({
          quota: p,
          quotaRefreshing: !1,
          quotaStale: !1,
          quotaFetchedAtMs: Date.now()
        });
      } catch {
        w({ quotaRefreshing: !1, quotaStale: !0 });
      }
    },
    openPopoutWindow: async () => {
      w({ popoutState: "opening" });
      try {
        await n.request("/api/popout", { action: "open" }), w({ popoutState: "opened" });
      } catch {
        w({ popoutState: "failed" });
      }
    },
    togglePopoutPin: async () => {
      const p = !h.popoutPinned;
      w({ popoutPinned: p }), h.isFramelessIsland && X({ type: "setPin", enabled: p }, o ?? void 0), await Promise.allSettled([
        n.request("/api/popout", { action: "setAlwaysOnTop", enabled: p, alwaysOnTop: p })
      ]);
    },
    jumpToSection: (p) => {
      w({ activeSection: p });
      const v = e?.getElementById(p);
      v && v.tagName === "DETAILS" && (v.open = !0), v && typeof v.scrollIntoView == "function" && v.scrollIntoView({ behavior: "smooth", block: "start" });
    },
    setActiveSection: (p) => {
      h.activeSection !== p && w({ activeSection: p });
    },
    setGlobalKeepalive: async (p) => {
      if (!h.globalKeepaliveHydrated) return;
      const v = Math.max(0, Math.min(20, Math.round(p)));
      if (v === h.globalKeepaliveMax) return;
      const C = h.globalKeepaliveMax, I = ++S;
      _ += 1, w({ globalKeepaliveMax: v });
      try {
        await n.request("/api/watchdog/action", {
          action: "setGlobalKeepalive",
          maxCount: v,
          enabled: v > 0
        });
      } catch {
        S === I && w({ globalKeepaliveMax: C });
      } finally {
        _ = Math.max(0, _ - 1);
      }
    },
    setTtlKeepalive: async (p) => {
      const v = W();
      await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: p.resetCount ? "resetTtlKeepalive" : p.followGlobal ? "resetTtlKeepaliveOverride" : "setTtlKeepalive",
          ...v ? { conversationId: v } : {},
          ...p.enabled !== void 0 ? { enabled: p.enabled } : {},
          ...p.maxCount !== void 0 ? { maxCount: p.maxCount } : {},
          ...p.intervalSec !== void 0 ? { intervalSec: p.intervalSec } : {},
          ...p.followGlobal !== void 0 ? { followGlobal: p.followGlobal } : {},
          ...p.resetCount !== void 0 ? { resetCount: p.resetCount } : {}
        })
      ]), await J(!1);
    },
    toggleTtlNotify: async () => {
      const p = !h.ttlNotifyEnabled;
      Ne(r, Bn, p), w({ ttlNotifyEnabled: p }), await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "setDesktopNotify",
          enabled: p
        })
      ]);
    },
    warmCacheNow: async () => {
      const p = W();
      w({ warmPending: !0 });
      try {
        await n.request("/api/watchdog/action", {
          action: "manualKeepalive",
          ...p ? { conversationId: p } : {}
        });
      } catch {
      } finally {
        w({ warmPending: !1 });
      }
      await J(!1);
    },
    setErrorViewerOpen: (p) => {
      w({ errorViewerOpen: p });
    },
    toggleHandoffDrawer: async () => {
      if (h.handoffOpen) {
        P = !1, w({ handoffOpen: !1 });
        return;
      }
      P = !1, w({ handoffOpen: !0 }), await ge("brief", { pinRescue: !1 });
    },
    closeHandoffDrawer: () => {
      P = !1, w({ handoffOpen: !1 });
    },
    loadHandoffBrief: async () => {
      await ge("brief", { pinRescue: !1 });
    },
    setHandoffGreetingMode: (p) => {
      const v = bn(
        { mode: p, custom: h.handoffGreeting.custom },
        r
      );
      w({ handoffGreeting: v });
    },
    setHandoffGreetingCustom: (p) => {
      const v = Zn(p), C = bn(
        { mode: "custom", custom: v },
        r
      );
      w({ handoffGreeting: C });
    },
    copyHandoffBrief: async () => {
      const p = await Fe("brief", (v) => v.markdown || "", {
        allowPinnedRescue: !0
      });
      le(p ? "brief" : "error");
    },
    copyHandoffPrompt: async () => {
      const p = await Fe(
        "brief",
        (v) => Sn(v, h.locale, h.handoffGreeting),
        { allowPinnedRescue: !0 }
      );
      le(p ? "prompt" : "error");
    },
    copyCompactCommand: async () => {
      const p = await Fe(
        "brief",
        (v) => En(v, h.locale),
        { allowPinnedRescue: !0 }
      );
      le(p ? "compact" : "error");
    },
    refreshSafetyAudit: async () => {
      w({ safetyRefreshing: !0 });
      try {
        const p = await n.request("/api/safety-audit");
        w({ safety: p, safetyRefreshing: !1 });
      } catch {
        w({ safetyRefreshing: !1 });
      }
    },
    toggleSafetyDetails: () => {
      w({ safetyDetailsOpen: !h.safetyDetailsOpen });
    },
    toggleSafetyBurnAlert: async () => {
      const p = !h.safetyBurnAlertEnabled;
      Ne(r, Ln, p), w({ safetyBurnAlertEnabled: p }), await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "setDesktopNotify",
          enabled: p
        })
      ]);
    },
    copySafetyRedactedEvidence: async () => {
      const p = h.safety?.audit, v = {
        status: p?.status ?? h.safety?.status ?? "not_detected",
        parseStatus: p?.parseStatus ?? "unknown",
        recognizedLines: p?.recognizedLines ?? 0,
        oversizedLinesSkipped: p?.oversizedLinesSkipped ?? 0,
        bytesScanned: p?.bytesScanned ?? 0,
        stage1Total: p?.stage1Total ?? 0,
        precheckCalls: p?.precheckCalls ?? 0,
        heavyCalls: p?.heavyCalls ?? 0,
        heavyCharsTotal: p?.heavyCharsTotal ?? 0,
        rateLimit429Count: p?.rateLimit429Count ?? 0,
        fallbackEscalationCount: p?.fallbackEscalationCount ?? 0
      }, C = await Ee(JSON.stringify(v, null, 2));
      w({ safetyCopyStatus: C ? "copied" : "error" }), L && clearTimeout(L), L = setTimeout(() => {
        w({ safetyCopyStatus: null });
      }, 2200);
    },
    // Band 2: Stall Watchdog & Remote Push Alerts
    toggleWatchdogDesktopNotify: async () => {
      const p = !h.watchdogDesktopNotify;
      Ne(r, Fn, p), w({ watchdogDesktopNotify: p }), await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "setDesktopNotify", enabled: p })
      ]);
    },
    toggleWatchdogGuard: async () => {
      const v = !(h.watchdogGuardOverride ?? h.watchdog?.enabled ?? !0);
      w({ watchdogGuardOverride: v }), !v && (h.watchdog?.sessions?.length ?? 0) > 0 && await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "clearAllActive" })
      ]);
    },
    selectWatchdogSession: async (p) => {
      const v = p.trim();
      v && (w({ autoFollow: !1, lockedConversationId: v }), j(), await Promise.allSettled([
        n.request("/api/watchdog/action", { action: "focus", conversationId: v })
      ]), await J(!1));
    },
    snoozeWatchdog: async (p) => {
      const v = p.trim();
      v && (await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "snooze",
          conversationId: v,
          snoozeSec: 300
        })
      ]), await J(!1));
    },
    markWatchdogIdle: async (p) => {
      const v = p.trim();
      v && (await Promise.allSettled([
        n.request("/api/watchdog/action", {
          action: "markIdle",
          conversationId: v
        })
      ]), await J(!1));
    },
    copyWatchdogRescueBrief: async () => {
      const p = await Fe("agent", (v) => v.markdown || "", {
        allowPinnedRescue: !1,
        pinRescue: !0
      });
      w({ watchdogCopyStatus: p ? "copied" : "error" }), setTimeout(() => w({ watchdogCopyStatus: null }), 2e3);
    },
    openWatchdogRescueDrawer: async () => {
      w({ handoffOpen: !0 }), await ge("brief", { pinRescue: !0 });
      const p = e?.getElementById("kv-handoff-drawer");
      p && typeof p.scrollIntoView == "function" && p.scrollIntoView({ behavior: "smooth", block: "nearest" });
    },
    ...Si({ getState: () => h, patch: w, api: n, storage: r }),
    setSearchQuery: (p) => {
      w({ searchQuery: p });
    },
    executeSearch: Gt,
    inspectSource: async (p, v) => {
      const C = ++A;
      w({
        searchQuery: v,
        searchLoading: !0,
        searchError: "",
        searchMode: "chunks",
        searchChunks: [],
        searchHits: [],
        searchChunksLabel: v
      });
      try {
        const I = W(), z = await n.request("/api/source-chunks", {
          sourceId: p,
          scope: h.scope,
          ...I ? { conversationId: I } : {}
        });
        if (C !== A) return;
        if (Array.isArray(z.chunks) && z.chunks.length > 0) {
          w({
            searchLoading: !1,
            searchMode: "chunks",
            searchChunks: z.chunks,
            searchChunksLabel: v
          });
          const ce = e?.getElementById("search-inspector-card");
          ce && typeof ce.scrollIntoView == "function" && ce.scrollIntoView({ behavior: "smooth" });
          return;
        }
      } catch {
        if (C !== A) return;
      }
      C === A && await Gt(v);
    },
    purgeScope: async () => {
      w({ purgeLoading: !0, purgeError: "" });
      try {
        const p = W();
        await n.request("/api/purge", {
          scope: h.scope,
          ...p ? { conversationId: p } : {}
        }), w({ purgeLoading: !1 }), await J(!0);
      } catch (p) {
        w({
          purgeLoading: !1,
          purgeError: p instanceof Error ? p.message : String(p)
        });
      }
    },
    ...Ci({
      getState: () => h,
      patch: w,
      api: n,
      storage: r,
      getSessionId: W,
      onRefresh: () => J(!0)
    }),
    // Frameless Dynamic Island & Popout Companion
    expandFramelessIsland: N,
    collapseFramelessIsland: Se,
    handleFramelessCapsuleClick: () => {
      h.isFramelessIsland && (Date.now() < K || (te.clearHoverSuppress(), N({ lock: !1 })));
    },
    handleFramelessDragMouseDown: (p = 1) => {
      if (h.isFramelessIsland) {
        if (h.islandExpanded && p >= 2) {
          const v = !h.islandLocked;
          w({ islandLocked: v }), X({ type: "setLocked", locked: v }, o ?? void 0);
          return;
        }
        K = Date.now() + 350, X({ type: "startDrag" }, o ?? void 0);
      }
    },
    toggleFramelessLock: () => {
      if (!h.isFramelessIsland) return;
      const p = !h.islandLocked;
      w({ islandLocked: p }), X({ type: "setLocked", locked: p }, o ?? void 0), p && !h.islandExpanded && N({ lock: !0 });
    },
    toggleFramelessHostOnly: async () => {
      if (!h.isFramelessIsland) return;
      const p = !h.islandHostOnly;
      try {
        const v = await n.request("/api/popout", { action: "setHostOnly", enabled: p });
        w({ islandHostOnly: v.hostOnly }), X({ type: "setHostOnly", enabled: v.hostOnly }, o ?? void 0);
      } catch {
      }
    },
    toggleFramelessShowQuota: async () => {
      if (!h.isFramelessIsland) return;
      const p = !h.popoutShowQuota;
      try {
        const v = await n.request("/api/popout", { action: "setShowQuota", enabled: p });
        w({ popoutShowQuota: v.showQuota }), pe(!1, !0);
      } catch {
      }
    },
    toggleFramelessAutoLaunch: async () => {
      if (!h.isFramelessIsland) return;
      const p = !h.islandAutoLaunch;
      try {
        const v = await n.request("/api/popout", { action: "setAutoLaunch", enabled: p });
        w({ islandAutoLaunch: v.autoLaunch });
      } catch {
      }
    },
    closeFramelessIsland: () => {
      if (!X({ type: "close" }, o ?? void 0))
        try {
          o?.close?.();
        } catch {
        }
    },
    quickCopyPopoutHandoff: async (p) => {
      if (!h.popoutQuickBusyKind) {
        w({ popoutQuickBusyKind: p });
        try {
          const v = await Fe(
            "brief",
            (C) => p === "prompt" ? Sn(C, h.locale, h.handoffGreeting) : p === "compact" ? En(C, h.locale) : C.markdown,
            { allowPinnedRescue: !1, pinRescue: !1 }
          );
          w({
            popoutQuickBusyKind: "",
            popoutQuickCopyStatus: v ? p : "error"
          }), setTimeout(() => w({ popoutQuickCopyStatus: null }), 2e3);
        } catch {
          w({ popoutQuickBusyKind: "", popoutQuickCopyStatus: "error" });
        }
      }
    }
  };
}
const xi = {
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
}, Ei = {
  webhook: "rnChannelWebhook",
  telegram: "rnChannelTelegram",
  feishu: "rnChannelFeishu",
  dingtalk: "rnChannelDingtalk",
  bark: "rnChannelBark",
  ntfy: "rnChannelNtfy"
}, Bi = {
  stall: "rnEventStall",
  safety_monitor: "rnEventSafety",
  watermark_critical: "rnEventWatermark",
  keepalive_exhausted: "rnEventKeepalive"
};
function In(t, n) {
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
function Li(t, n) {
  if (t.length === 0) return null;
  if (n) {
    const r = t.find((s) => s.conversationId === n);
    if (r) return r;
  }
  const e = t.find((r) => r.severity === "stalled" || r.severity === "suspect");
  if (e) return e;
  const o = t.find((r) => r.phase !== "IDLE");
  return o || (t[0] ?? null);
}
function Fi({ state: t, store: n }) {
  const { locale: e } = t, o = t.watchdog, r = o, s = t.watchdogGuardOverride ?? (o ? o.enabled : !0), c = r?.desktopNotifyEnabled !== void 0 ? r.desktopNotifyEnabled : t.watchdogDesktopNotify, u = o?.sessions ?? [], f = !t.autoFollow && t.lockedConversationId || t.island?.activeConversationId || t.stats?.sessionId || "", l = s ? Li(u, f) : null, m = l, y = !l || l.phase === "IDLE", d = l?.severity ?? "idle", g = e === "zh" ? "：" : ": ";
  let k = "badge is-ok", T = i(e, "wdSevIdle");
  s ? !y && l && (d === "stalled" ? (k = "badge is-danger", T = i(e, "wdSevStalled")) : d === "suspect" ? (k = "badge is-warn", T = i(e, "wdSevSuspect")) : d === "snoozed" ? (k = "badge is-accent", T = i(e, "wdSevSnoozed")) : (k = "badge is-ok", T = i(e, "wdSevActive"))) : (k = "badge", T = i(e, "wdSevOff"));
  const h = Math.max(0, Math.round(l?.silentSec ?? 0)), x = Math.max(0, Math.round(l?.stalledSec ?? 0)), b = Math.max(
    5,
    Math.round(l?.suspectSec ?? (x > 0 ? x * 0.6 : 60))
  ), M = x > 0 ? Math.max(0, Math.min(100, h / x * 100)) : 0, F = s && !!(l && l.phase !== "IDLE" && (d === "suspect" || d === "stalled")), L = m?.diagnosis && (e === "zh" ? m.diagnosis.labelZh : m.diagnosis.label) ? (e === "zh" ? m.diagnosis.labelZh : m.diagnosis.label) ?? "" : l ? In(e, l.phase) : i(e, "wdDefaultCauseLabel"), B = (m?.diagnosis && (e === "zh" ? m.diagnosis.tipsZh : m.diagnosis.tips) ? (e === "zh" ? m.diagnosis.tipsZh : m.diagnosis.tips) ?? [] : [i(e, "wdDefaultTipCheck"), i(e, "wdDefaultTipCompact")]).slice(0, 2), O = s ? u.filter(
    (E) => E.conversationId !== l?.conversationId && (E.severity === "stalled" || E.severity === "suspect")
  ) : [], P = u.filter((E) => !E.isSubagent).slice(0, 8), S = P.length >= 2 || P.length >= 1 && P.some((E) => E.conversationId !== f), _ = t.remoteNotify, K = _.enabled ? _.circuitRetryInSec > 0 ? i(e, "rnStatusCircuitOpen", { s: _.circuitRetryInSec }) : _.configured ? i(e, "rnStatusOn", { ch: i(e, Ei[_.channel]) }) : i(e, "rnStatusUnconfigured") : i(e, "rnStatusOff"), re = _.enabled ? _.circuitRetryInSec > 0 || !_.configured ? "badge is-warn" : "badge is-ok" : "badge", G = _.channel, Q = G !== "telegram", ae = G === "telegram" || G === "ntfy";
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
                class: `toggle-chip ${c ? "is-on" : ""}`,
                "data-enabled": c ? "1" : "0",
                "aria-pressed": c,
                title: i(e, "wdNotifyTip"),
                onClick: () => void n.toggleWatchdogDesktopNotify(),
                children: [
                  i(e, "wdNotifyLabel"),
                  g,
                  i(e, c ? "stateOn" : "stateOff")
                ]
              }
            ),
            /* @__PURE__ */ a(
              "button",
              {
                id: "wd-enable-btn",
                type: "button",
                class: `toggle-chip ${s ? "is-on" : ""}`,
                "data-enabled": s ? "1" : "0",
                "aria-pressed": s,
                title: i(e, "wdEnableTip"),
                onClick: () => void n.toggleWatchdogGuard(),
                children: [
                  i(e, "wdEnableLabel"),
                  g,
                  i(e, s ? "stateOn" : "stateOff")
                ]
              }
            )
          ] })
        ] }),
        /* @__PURE__ */ a("div", { class: "meta-strip", children: [
          /* @__PURE__ */ a("span", { id: "wd-severity-badge", class: k, children: T }),
          (!s || y) && /* @__PURE__ */ a("span", { id: "wd-status-hint", class: "wd-status-hint", children: s ? l?.subphase === "stopped_bg_pending" ? i(e, "wdHintIdleBg") : i(e, "wdHintIdle") : i(e, "wdHintOff") }),
          s && !y && l && /* @__PURE__ */ a(me, { children: [
            /* @__PURE__ */ a(
              "span",
              {
                id: "wd-phase-badge",
                class: `badge ${l.phase === "SUBAGENT_BG" ? "is-accent" : ""}`,
                children: In(e, l.phase)
              }
            ),
            /* @__PURE__ */ a(
              "span",
              {
                id: "wd-bucket-badge",
                class: "badge",
                title: [l.workspaceLabel, l.convTitle, l.conversationId].filter(Boolean).join(" · "),
                children: [
                  (() => {
                    const E = m?.bucket ? xi[m.bucket] : void 0;
                    return E ? i(e, E) : l.subphase || l.phase;
                  })(),
                  l.contextTokens > 0 ? ` · ${Math.round(l.contextTokens / 1e3)}k` : "",
                  l.isSubagent ? ` · ${i(e, "wdSubagentTag")}` : ""
                ]
              }
            ),
            l.activeTool && /* @__PURE__ */ a(
              "span",
              {
                id: "wd-tool-badge",
                class: "badge is-accent",
                title: l.activeToolSummary || l.activeTool,
                children: [
                  l.activeTool,
                  l.activeToolSummary ? `: ${l.activeToolSummary.slice(0, 42)}` : ""
                ]
              }
            )
          ] }),
          s && m?.transcriptGrowing && /* @__PURE__ */ a("span", { id: "wd-meta-extra", class: "badge is-ok", children: i(e, "wdTranscriptGrowing") }),
          s && !m?.transcriptGrowing && (r?.sleepGuard?.triggeredCount ?? 0) > 0 && /* @__PURE__ */ a("span", { id: "wd-meta-extra", class: "badge is-accent", children: i(e, "wdSleepGuardTag") })
        ] }),
        s && !y && x > 0 && /* @__PURE__ */ a("div", { id: "wd-timer-row", class: "kv-ttl-box", children: [
          /* @__PURE__ */ a("div", { class: "kv-ttl-head", children: [
            /* @__PURE__ */ a("span", { id: "wd-timer-label", children: i(e, "wdSilenceLabel") }),
            /* @__PURE__ */ a(
              "span",
              {
                id: "wd-timer-text",
                class: `tabular ${d === "stalled" ? "val-danger" : d === "suspect" ? "val-warn" : "val-ok"}`,
                children: i(e, "wdTimerFmt", {
                  silent: ee(h),
                  thresh: ee(x),
                  warn: ee(b)
                })
              }
            )
          ] }),
          /* @__PURE__ */ a("div", { id: "wd-bar-track", class: "kv-ttl-track", children: /* @__PURE__ */ a(
            "div",
            {
              id: "wd-bar-fill",
              class: `kv-ttl-fill ${d === "stalled" ? "is-cold" : d === "suspect" ? "is-warn" : ""}`,
              style: { width: `${M.toFixed(1)}%` }
            }
          ) })
        ] }),
        F && l && /* @__PURE__ */ a(
          "div",
          {
            id: "wd-rescue-box",
            class: `wd-rescue-box ${d === "stalled" ? "is-stalled" : ""}`,
            children: [
              /* @__PURE__ */ a("div", { id: "wd-cause-title", class: "wd-cause-title", children: [
                d === "stalled" ? "!" : "~",
                " ",
                L
              ] }),
              /* @__PURE__ */ a("ol", { id: "wd-tips-list", class: "wd-tips-list", children: B.map((E, q) => /* @__PURE__ */ a("li", { children: E }, q)) }),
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
                    onClick: () => void n.snoozeWatchdog(l.conversationId),
                    children: i(e, "wdSnoozeBtn")
                  }
                ),
                /* @__PURE__ */ a(
                  "button",
                  {
                    id: "wd-clear-btn",
                    type: "button",
                    class: "btn btn-ghost btn-sm",
                    onClick: () => void n.markWatchdogIdle(l.conversationId),
                    children: i(e, "wdMarkIdleBtn")
                  }
                )
              ] })
            ]
          }
        ),
        O.length > 0 && /* @__PURE__ */ a("div", { id: "wd-other-alerts", class: "wd-other-alerts", children: [
          /* @__PURE__ */ a("span", { children: i(e, "wdOtherAlertPrefix") }),
          O.map((E) => {
            const q = [E.workspaceLabel, E.convTitle].filter(Boolean).join(" · ") || E.conversationId.slice(0, 8), w = i(e, E.severity === "stalled" ? "wdSevStalled" : "wdSevSuspect");
            return /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                class: `badge ${E.severity === "stalled" ? "is-danger" : "is-warn"}`,
                title: E.conversationId,
                onClick: () => void n.selectWatchdogSession(E.conversationId),
                children: [
                  q,
                  ": ",
                  w,
                  " ",
                  ee(E.silentSec)
                ]
              },
              E.conversationId
            );
          })
        ] }),
        S && /* @__PURE__ */ a("div", { id: "wd-session-switcher", class: "wd-session-switcher", children: [
          /* @__PURE__ */ a("span", { children: i(e, "wdSessionsPrefix") }),
          P.map((E) => {
            const q = E.conversationId === f, w = [E.workspaceLabel, E.convTitle].filter(Boolean).join(" · ") || E.conversationId.slice(0, 8), ie = E.contextTokens >= 1e3 ? ` · ${Math.round(E.contextTokens / 1e3)}k` : "", Te = E.severity === "stalled" ? "is-danger" : E.severity === "suspect" ? "is-warn" : E.phase !== "IDLE" ? "is-info" : "";
            return /* @__PURE__ */ a(
              "button",
              {
                type: "button",
                class: `wd-session-pill ${Te} ${q ? "is-current" : ""}`,
                "aria-current": q ? "true" : void 0,
                title: i(e, q ? "wdCurrentSessionTip" : "wdJumpTip", {
                  id: E.conversationId
                }),
                onClick: () => void n.selectWatchdogSession(E.conversationId),
                children: /* @__PURE__ */ a("span", { class: "truncate", children: [
                  w,
                  ie
                ] })
              },
              E.conversationId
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
              _.envLocked && /* @__PURE__ */ a("span", { id: "rn-override-badge", class: "badge is-warn", children: i(e, "rnEnvLockedBadge") }),
              /* @__PURE__ */ a("span", { id: "rn-status-pill", class: re, children: K })
            ] })
          ] }),
          /* @__PURE__ */ a("div", { class: "rn-body", children: [
            /* @__PURE__ */ a("div", { class: "rn-row", children: [
              /* @__PURE__ */ a(
                "button",
                {
                  id: "rn-enable-btn",
                  type: "button",
                  class: `toggle-chip ${_.enabled ? "is-on" : ""}`,
                  "data-enabled": _.enabled ? "1" : "0",
                  "aria-pressed": _.enabled,
                  disabled: _.envLocked,
                  onClick: () => n.toggleRemoteNotifyEnabled(),
                  children: [
                    i(e, "rnEnableLabel"),
                    g,
                    i(e, _.enabled ? "stateOn" : "stateOff")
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
                    value: _.channel,
                    disabled: _.envLocked,
                    onChange: (E) => n.setRemoteNotifyChannel(
                      E.target.value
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
                    value: String(_.cooldownSec),
                    disabled: _.envLocked,
                    onInput: (E) => n.setRemoteNotifyCooldown(Number(E.target.value || 300))
                  }
                )
              ] })
            ] }),
            Q && /* @__PURE__ */ a("div", { id: "rn-url-row", class: "rn-field-block", children: [
              /* @__PURE__ */ a("div", { class: "rn-field-head", children: [
                /* @__PURE__ */ a("label", { for: "rn-url-input", id: "rn-url-label", class: "rn-field-label", children: i(e, G === "bark" || G === "ntfy" ? "rnUrlServerLabel" : "rnUrlLabel") }),
                /* @__PURE__ */ a("span", { class: "rn-field-head-right", children: [
                  _.urlHint && /* @__PURE__ */ a("span", { id: "rn-url-hint", class: "rn-saved-hint", children: _.urlHint }),
                  _.urlHint && !_.envLocked && /* @__PURE__ */ a(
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
                    G === "bark" ? "rnUrlBarkPlaceholder" : G === "ntfy" ? "rnUrlNtfyPlaceholder" : "rnUrlPlaceholder"
                  ),
                  value: _.urlInput,
                  disabled: _.envLocked,
                  onInput: (E) => n.setRemoteNotifyField("urlInput", E.target.value)
                }
              )
            ] }),
            /* @__PURE__ */ a("div", { id: "rn-token-row", class: "rn-field-block", children: [
              /* @__PURE__ */ a("div", { class: "rn-field-head", children: [
                /* @__PURE__ */ a("label", { for: "rn-token-input", id: "rn-token-label", class: "rn-field-label", children: i(
                  e,
                  G === "telegram" ? "rnTokenBotLabel" : G === "bark" ? "rnTokenBarkLabel" : G === "ntfy" ? "rnTokenBearerLabel" : "rnTokenSecretLabel"
                ) }),
                /* @__PURE__ */ a("span", { class: "rn-field-head-right", children: [
                  _.hasToken && /* @__PURE__ */ a("span", { id: "rn-token-saved", class: "rn-saved-hint", children: i(e, "rnTokenSavedHint") }),
                  _.hasToken && !_.envLocked && /* @__PURE__ */ a(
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
                  value: _.tokenInput,
                  disabled: _.envLocked,
                  onInput: (E) => n.setRemoteNotifyField("tokenInput", E.target.value)
                }
              )
            ] }),
            ae && /* @__PURE__ */ a("div", { id: "rn-target-row", class: "rn-field-block", children: [
              /* @__PURE__ */ a("div", { class: "rn-field-head", children: [
                /* @__PURE__ */ a("label", { for: "rn-target-input", id: "rn-target-label", class: "rn-field-label", children: i(e, G === "ntfy" ? "rnTargetTopicLabel" : "rnTargetChatLabel") }),
                _.targetHint && /* @__PURE__ */ a("span", { id: "rn-target-hint", class: "rn-saved-hint", children: _.targetHint })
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
                    G === "ntfy" ? "rnTargetTopicPlaceholder" : "rnTargetChatPlaceholder"
                  ),
                  value: _.targetInput,
                  disabled: _.envLocked,
                  onInput: (E) => n.setRemoteNotifyField("targetInput", E.target.value)
                }
              )
            ] }),
            /* @__PURE__ */ a("div", { class: "rn-field-block", children: [
              /* @__PURE__ */ a("span", { class: "rn-field-label", children: i(e, "rnEventsLabel") }),
              /* @__PURE__ */ a("div", { class: "chip-group", children: Ft.map((E) => {
                const q = _.events.includes(E);
                return /* @__PURE__ */ a(
                  "button",
                  {
                    id: `rn-ev-${E}`,
                    type: "button",
                    class: `toggle-chip ${q ? "is-on" : ""}`,
                    "data-enabled": q ? "1" : "0",
                    "aria-pressed": q,
                    disabled: _.envLocked,
                    onClick: () => n.toggleRemoteNotifyEvent(E),
                    children: [
                      /* @__PURE__ */ a("span", { class: "toggle-chip-dot", "aria-hidden": "true" }),
                      /* @__PURE__ */ a("span", { children: i(e, Bi[E]) })
                    ]
                  },
                  E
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
                  disabled: _.envLocked || _.saving,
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
                  disabled: _.testing,
                  onClick: () => void n.testRemoteNotify(),
                  children: i(e, _.testing ? "rnTestingBtn" : "rnTestBtn")
                }
              )
            ] }),
            _.statusMsg && /* @__PURE__ */ a(
              "div",
              {
                id: "rn-status-msg",
                class: `rn-status-msg ${_.statusKind === "ok" ? "is-ok" : _.statusKind === "err" ? "is-err" : ""}`,
                role: "status",
                children: _.statusMsg
              }
            ),
            /* @__PURE__ */ a("div", { class: "footnote", children: i(e, "rnPrivacyHint") })
          ] })
        ] })
      ]
    }
  );
}
const Mi = [
  "kv-cache-card",
  "safety-audit-card",
  "watchdog-card",
  "savings-breakdown-card",
  "search-inspector-card",
  "exempt-accordion",
  "gates-health-accordion"
];
function Ii({ store: t }) {
  const [n, e] = Nt(() => t.getState());
  return Qe(() => (e(t.getState()), t.subscribe(() => {
    e(t.getState());
  })), [t]), Qe(() => {
    const o = (s) => {
      s.key === "Escape" && (t.setAppearanceMenuOpen(!1), t.setUpdateSourceMenuOpen(!1), t.setKeepaliveMenuOpen(!1));
    }, r = (s) => {
      const c = s.target;
      c && (c.closest("#appearance-menu-fold") || t.setAppearanceMenuOpen(!1), c.closest("#update-source-fold") || t.setUpdateSourceMenuOpen(!1), c.closest("#kv-keepalive-group") || t.setKeepaliveMenuOpen(!1));
    };
    return document.addEventListener("keydown", o), document.addEventListener("click", r), () => {
      document.removeEventListener("keydown", o), document.removeEventListener("click", r);
    };
  }, [t]), Qe(() => {
    if (typeof IntersectionObserver > "u") return;
    const o = new IntersectionObserver(
      (r) => {
        for (const s of r)
          if (s.isIntersecting && s.target.id) {
            t.setActiveSection(s.target.id);
            break;
          }
      },
      { rootMargin: "-20% 0px -65% 0px", threshold: 0.01 }
    );
    for (const r of Mi) {
      const s = document.getElementById(r);
      s && o.observe(s);
    }
    return () => o.disconnect();
  }, [t]), /* @__PURE__ */ a("div", { class: "shell", children: [
    /* @__PURE__ */ a(Pa, { state: n, store: t }),
    /* @__PURE__ */ a(ri, { state: n, store: t }),
    /* @__PURE__ */ a("main", { class: "main-bands", children: [
      /* @__PURE__ */ a(Qa, { state: n, store: t }),
      /* @__PURE__ */ a(Ya, { state: n, store: t }),
      /* @__PURE__ */ a(Fi, { state: n, store: t }),
      /* @__PURE__ */ a(Za, { state: n }),
      /* @__PURE__ */ a(Xa, { state: n, store: t }),
      /* @__PURE__ */ a(Ma, { state: n, store: t }),
      /* @__PURE__ */ a(Oa, { state: n, store: t })
    ] })
  ] });
}
function Pi(t) {
  const n = new Gn();
  window.apiFetch = n.raw.bind(n);
  const e = _i({ api: n });
  return ma(/* @__PURE__ */ a(Ii, { store: e }), t), e.start(), e;
}
if (typeof document < "u") {
  const t = document.getElementById("app");
  t && Pi(t);
}
export {
  Pi as mountDashboard
};
