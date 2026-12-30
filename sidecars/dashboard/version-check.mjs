import { verify as verifyCryptoSignature } from "node:crypto";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { getHeader } from "./http-helpers.mjs";

export const REPO = "zou172866/Antigravity-agy-dart";
export const RELEASES_URL = `https://github.com/${REPO}/releases`;
export const LATEST_RELEASE_API = `https://api.github.com/repos/${REPO}/releases/latest`;
export const LATEST_MANIFEST_RAW_URL = `https://raw.githubusercontent.com/${REPO}/main/latest.json`;
export const LATEST_MANIFEST_JSDELIVR_URL = `https://cdn.jsdelivr.net/gh/${REPO}@main/latest.json`;
export const GO_BRIDGE_VERSION = "1.22.18";
export const CN_MIRROR_PREFIXES = Object.freeze([
  "https://ghfast.top/",
  "https://gh-proxy.com/"
]);
export const VALID_UPDATE_SOURCES = new Set(["auto", "official", "cn"]);
export const VERSION_ROUTE = "/api/version";
export const RELEASE_DOWNLOAD_PATH_PREFIX = `/${REPO}/releases/download/`;

export const RELEASE_MANIFEST_SIGNATURE_ALG = "ed25519";
export const RELEASE_MANIFEST_KEY_ID = "v1";
export const ISLAND_WIN_X64_ASSET_NAME = "agy-dart-island-win-x64.exe";
export const ISLAND_BINARY_SIGNING_DOMAIN = "agy-dart-island-binary-v1";
export const RELEASE_MANIFEST_PUBLIC_KEY_PEM = [
  "-----BEGIN PUBLIC KEY-----",
  "MCowBQYDK2VwAyEAvNHsUNkBkPc5D7eJcphxEOnR4PV/5n6kvmcZHIz8utc=",
  "-----END PUBLIC KEY-----"
].join("\n");

export const MANIFEST_ALLOWED_HOSTS = Object.freeze(
  new Set(["raw.githubusercontent.com", "cdn.jsdelivr.net", "ghfast.top", "gh-proxy.com"])
);
export const GITHUB_API_ALLOWED_HOSTS = Object.freeze(new Set(["api.github.com"]));
export const MAX_MANIFEST_BYTES = 64 * 1024;
export const MAX_GITHUB_API_BYTES = 512 * 1024;
export const MAX_MANIFEST_REDIRECTS = 2;
const REDIRECT_STATUSES = new Set([301, 302, 303, 307, 308]);

/**
 * Build the domain-separated canonical payload signed by Ed25519 for static latest.json manifests.
 * Returns empty string if any security-critical field is missing or malformed.
 */
export function buildReleaseManifestSigningPayload({
  version = "",
  tag = "",
  assetName = "",
  assetUrl = "",
  assetSha256 = ""
} = {}) {
  const cleanVersion = typeof version === "string" ? version.trim() : "";
  const cleanTag = typeof tag === "string" ? tag.trim() : "";
  const cleanAssetName = typeof assetName === "string" ? assetName.trim() : "";
  const cleanAssetUrl = typeof assetUrl === "string" ? assetUrl.trim() : "";
  const cleanSha = typeof assetSha256 === "string" ? assetSha256.trim().toLowerCase() : "";
  if (!cleanVersion || !cleanTag || !cleanAssetName || !cleanAssetUrl || !/^[0-9a-f]{64}$/.test(cleanSha)) {
    return "";
  }
  if ([cleanVersion, cleanTag, cleanAssetName, cleanAssetUrl].some((s) => /[\r\n\0]/.test(s))) {
    return "";
  }
  return (
    [
      "agy-dart-release-manifest-v1",
      `version=${cleanVersion}`,
      `tag=${cleanTag}`,
      `assetName=${cleanAssetName}`,
      `assetUrl=${cleanAssetUrl}`,
      `assetSha256=${cleanSha}`
    ].join("\n") + "\n"
  );
}

/**
 * Verify an Ed25519 detached signature over a static release manifest's canonical payload.
 */
export function verifyReleaseManifestSignature(
  manifest,
  { publicKeyPem = RELEASE_MANIFEST_PUBLIC_KEY_PEM, expectedKeyId = RELEASE_MANIFEST_KEY_ID } = {}
) {
  if (!manifest || typeof manifest !== "object" || Array.isArray(manifest)) return false;
  const alg = typeof manifest.signatureAlg === "string" ? manifest.signatureAlg.trim().toLowerCase() : "";
  const keyId = typeof manifest.signatureKeyId === "string" ? manifest.signatureKeyId.trim() : "";
  const sigB64 = typeof manifest.signature === "string" ? manifest.signature.trim() : "";
  if (alg !== RELEASE_MANIFEST_SIGNATURE_ALG) return false;
  if (expectedKeyId && keyId !== expectedKeyId) return false;
  if (!sigB64 || sigB64.length > 256 || !/^[A-Za-z0-9+/]+={0,2}$/.test(sigB64)) return false;

  const sigBuf = Buffer.from(sigB64, "base64");
  if (sigBuf.length !== 64 || sigBuf.toString("base64") !== sigB64) return false;

  const payload = buildReleaseManifestSigningPayload({
    version: manifest.version,
    tag: manifest.tag,
    assetName: manifest.assetName,
    assetUrl: manifest.assetUrl,
    assetSha256: manifest.assetSha256
  });
  if (!payload || !publicKeyPem) return false;

  try {
    return verifyCryptoSignature(null, Buffer.from(payload, "utf8"), publicKeyPem, sigBuf);
  } catch {
    return false;
  }
}

/**
 * Build the domain-separated canonical payload signed by Ed25519 for native WinExe island assets.
 * Returns empty string if any security-critical field is missing or malformed.
 */
export function buildIslandBinarySigningPayload({
  version = "",
  tag = "",
  platform = "win32-x64",
  assetName = ISLAND_WIN_X64_ASSET_NAME,
  assetUrl = "",
  assetSha256 = ""
} = {}) {
  const cleanVersion = typeof version === "string" ? version.trim() : "";
  const cleanTag = typeof tag === "string" ? tag.trim() : "";
  const cleanPlatform = typeof platform === "string" ? platform.trim() : "";
  const cleanAssetName = typeof assetName === "string" ? assetName.trim() : "";
  const cleanAssetUrl = typeof assetUrl === "string" ? assetUrl.trim() : "";
  const cleanSha = typeof assetSha256 === "string" ? assetSha256.trim().toLowerCase() : "";
  if (
    !cleanVersion ||
    !cleanTag ||
    !cleanPlatform ||
    !cleanAssetName ||
    !cleanAssetUrl ||
    /[\r\n\0]/.test(cleanVersion) ||
    /[\r\n\0]/.test(cleanTag) ||
    /[\r\n\0]/.test(cleanPlatform) ||
    /[\r\n\0]/.test(cleanAssetName) ||
    /[\r\n\0]/.test(cleanAssetUrl) ||
    !/^[0-9a-f]{64}$/.test(cleanSha)
  ) {
    return "";
  }
  return (
    [
      ISLAND_BINARY_SIGNING_DOMAIN,
      `version=${cleanVersion}`,
      `tag=${cleanTag}`,
      `platform=${cleanPlatform}`,
      `assetName=${cleanAssetName}`,
      `assetUrl=${cleanAssetUrl}`,
      `assetSha256=${cleanSha}`
    ].join("\n") + "\n"
  );
}

/**
 * Verify an Ed25519 detached signature over an island binary entry's canonical payload.
 */
export function verifyIslandBinarySignature(
  entry,
  { publicKeyPem = RELEASE_MANIFEST_PUBLIC_KEY_PEM, expectedKeyId = RELEASE_MANIFEST_KEY_ID } = {}
) {
  if (!entry || typeof entry !== "object" || Array.isArray(entry)) return false;
  const alg = typeof entry.signatureAlg === "string" ? entry.signatureAlg.trim().toLowerCase() : "";
  const keyId = typeof entry.signatureKeyId === "string" ? entry.signatureKeyId.trim() : "";
  const sigB64 = typeof entry.signature === "string" ? entry.signature.trim() : "";
  if (alg !== RELEASE_MANIFEST_SIGNATURE_ALG) return false;
  if (expectedKeyId && keyId !== expectedKeyId) return false;
  if (!sigB64 || sigB64.length > 256 || !/^[A-Za-z0-9+/]+={0,2}$/.test(sigB64)) return false;

  const sigBuf = Buffer.from(sigB64, "base64");
  if (sigBuf.length !== 64 || sigBuf.toString("base64") !== sigB64) return false;

  const payload = buildIslandBinarySigningPayload({
    version: entry.version,
    tag: entry.tag,
    platform: entry.platform === undefined ? "win32-x64" : entry.platform,
    assetName: entry.assetName,
    assetUrl: entry.assetUrl,
    assetSha256: entry.assetSha256
  });
  if (!payload || !publicKeyPem) return false;

  try {
    return verifyCryptoSignature(null, Buffer.from(payload, "utf8"), publicKeyPem, sigBuf);
  } catch {
    return false;
  }
}

/**
 * Parse and unconditionally Ed25519-verify the optional `islandWinX64` manifest entry.
 * Returns null on any missing/mismatched field or invalid signature (fail-closed, fail-isolated).
 */
export function parseIslandWinX64ManifestEntry(
  rawEntry,
  {
    version = "",
    tag = "",
    publicKeyPem = RELEASE_MANIFEST_PUBLIC_KEY_PEM,
    expectedKeyId = RELEASE_MANIFEST_KEY_ID
  } = {}
) {
  if (!rawEntry || typeof rawEntry !== "object" || Array.isArray(rawEntry)) return null;
  if (rawEntry.platform !== undefined && rawEntry.platform !== "win32-x64") return null;

  const explicitVersion = typeof version === "string" ? version.trim() : "";
  const explicitTag = typeof tag === "string" ? tag.trim() : "";
  const entryVersion = typeof rawEntry.version === "string" ? rawEntry.version.trim() : "";
  const entryTag = typeof rawEntry.tag === "string" ? rawEntry.tag.trim() : "";
  if (explicitVersion && entryVersion && entryVersion !== explicitVersion) return null;
  if (explicitTag && entryTag && entryTag !== explicitTag) return null;

  const rawVer = explicitVersion || entryVersion || explicitTag || entryTag;
  const parsedVer = parseVersion(rawVer);
  if (!parsedVer || parsedVer.pre.length > 0) return null;

  const releaseTag = explicitTag || entryTag || `v${parsedVer.version}`;
  const parsedTag = parseVersion(releaseTag);
  if (!parsedTag || parsedTag.pre.length > 0 || parsedTag.version !== parsedVer.version) return null;

  const assetName = typeof rawEntry.assetName === "string" ? rawEntry.assetName.trim() : "";
  if (assetName !== ISLAND_WIN_X64_ASSET_NAME) return null;

  const rawAssetUrl = typeof rawEntry.assetUrl === "string" ? rawEntry.assetUrl.trim() : "";
  if (!isValidReleaseAssetUrl(rawAssetUrl)) return null;
  const canonicalAssetUrl = new URL(rawAssetUrl).href;
  const expectedAssetUrl = `https://github.com/${REPO}/releases/download/${releaseTag}/${ISLAND_WIN_X64_ASSET_NAME}`;
  if (canonicalAssetUrl !== expectedAssetUrl) return null;

  const assetSha256 = typeof rawEntry.assetSha256 === "string" ? rawEntry.assetSha256.trim().toLowerCase() : "";
  if (!/^[0-9a-f]{64}$/.test(assetSha256)) return null;

  const candidate = {
    version: parsedVer.version,
    tag: releaseTag,
    platform: "win32-x64",
    assetName: ISLAND_WIN_X64_ASSET_NAME,
    assetUrl: canonicalAssetUrl,
    assetSha256,
    signatureAlg: typeof rawEntry.signatureAlg === "string" ? rawEntry.signatureAlg.trim().toLowerCase() : "",
    signatureKeyId: typeof rawEntry.signatureKeyId === "string" ? rawEntry.signatureKeyId.trim() : "",
    signature: typeof rawEntry.signature === "string" ? rawEntry.signature.trim() : ""
  };
  if (!verifyIslandBinarySignature(candidate, { publicKeyPem, expectedKeyId })) {
    return null;
  }

  return {
    ...candidate,
    signatureVerified: true
  };
}

export function normalizeUpdateSource(source) {
  return typeof source === "string" && VALID_UPDATE_SOURCES.has(source.trim())
    ? source.trim()
    : "auto";
}

export function resolveEffectiveUpdateSource(source = "auto", lang = "zh") {
  const normalized = normalizeUpdateSource(source);
  if (normalized === "cn" || normalized === "official") return normalized;
  return typeof lang === "string" && lang.trim().toLowerCase().startsWith("en")
    ? "official"
    : "cn";
}

export function buildVersionCheckCandidates({ source = "auto", lang = "zh", useStaticManifest = true } = {}) {
  if (!useStaticManifest) {
    return [{ kind: "githubApi", url: LATEST_RELEASE_API, trustedHost: true }];
  }
  const effective = resolveEffectiveUpdateSource(source, lang);
  if (effective === "cn") {
    return [
      ...CN_MIRROR_PREFIXES.map((prefix) => ({
        kind: "manifest",
        url: `${prefix}${LATEST_MANIFEST_RAW_URL}`,
        staleProne: true,
        trustedHost: false
      })),
      { kind: "manifest", url: LATEST_MANIFEST_JSDELIVR_URL, staleProne: true, trustedHost: false },
      { kind: "manifest", url: LATEST_MANIFEST_RAW_URL, trustedHost: true },
      { kind: "githubApi", url: LATEST_RELEASE_API, trustedHost: true }
    ];
  }
  return [
    { kind: "manifest", url: LATEST_MANIFEST_RAW_URL, trustedHost: true },
    { kind: "manifest", url: LATEST_MANIFEST_JSDELIVR_URL, staleProne: true, trustedHost: false },
    { kind: "githubApi", url: LATEST_RELEASE_API, trustedHost: true }
  ];
}

export function parseStaticReleaseManifest(
  data,
  {
    requireSignature = false,
    publicKeyPem = RELEASE_MANIFEST_PUBLIC_KEY_PEM,
    expectedKeyId = RELEASE_MANIFEST_KEY_ID
  } = {}
) {
  if (!data || typeof data !== "object" || Array.isArray(data)) return null;
  const rawTag = typeof data.tag === "string" ? data.tag.trim() : "";
  const rawVer = typeof data.version === "string" ? data.version.trim() : rawTag;
  const parsed = parseVersion(rawVer);
  if (!parsed || parsed.pre.length > 0) return null;
  const releaseTag = rawTag || `v${parsed.version}`;
  const parsedTag = parseVersion(releaseTag);
  if (!parsedTag || parsedTag.version !== parsed.version) return null;
  const releaseUrl = `${RELEASES_URL}/tag/${encodeURIComponent(releaseTag)}`;
  const assetName = typeof data.assetName === "string" ? data.assetName.trim() : "";
  const assetUrl = typeof data.assetUrl === "string" ? data.assetUrl.trim() : "";
  const assetSha256 = typeof data.assetSha256 === "string" ? data.assetSha256.trim().toLowerCase() : "";
  const expectedName = `agy-dart-${parsed.version}.tgz`;
  const hasValidAsset =
    assetName === expectedName &&
    isValidReleaseAssetUrl(assetUrl) &&
    /^[0-9a-f]{64}$/.test(assetSha256);
  const canonicalAssetUrl = hasValidAsset ? new URL(assetUrl).href : "";

  const hasAnySignatureField =
    data.signature !== undefined ||
    data.signatureAlg !== undefined ||
    data.signatureKeyId !== undefined;
  let signatureVerified = false;
  if (requireSignature || hasAnySignatureField) {
    if (!hasValidAsset) return null;
    signatureVerified = verifyReleaseManifestSignature(
      {
        version: parsed.version,
        tag: releaseTag,
        assetName: expectedName,
        assetUrl: canonicalAssetUrl,
        assetSha256,
        signature: data.signature,
        signatureAlg: data.signatureAlg,
        signatureKeyId: data.signatureKeyId
      },
      { publicKeyPem, expectedKeyId }
    );
    if (!signatureVerified) return null;
  }

  // Unconditionally Ed25519-verify optional islandWinX64 (never bypassed even on trustedHost);
  // fail-isolated so invalid/missing islandWinX64 never breaks root .tgz manifest checks.
  const islandWinX64 =
    data.islandWinX64 !== undefined
      ? parseIslandWinX64ManifestEntry(data.islandWinX64, {
          version: parsed.version,
          tag: releaseTag,
          publicKeyPem,
          expectedKeyId
        })
      : null;

  return {
    latestVersion: parsed.version,
    releaseTag,
    releaseUrl,
    publishedAt: typeof data.publishedAt === "string" ? data.publishedAt : "",
    ...(hasValidAsset
      ? {
          assetName: expectedName,
          assetUrl: canonicalAssetUrl,
          assetSha256
        }
      : {}),
    ...(signatureVerified ? { signatureVerified: true } : {}),
    ...(islandWinX64 ? { islandWinX64 } : {})
  };
}

/**
 * Validate that a release asset URL is a canonical HTTPS URL under this repo's GitHub Releases
 * download prefix, rejecting backslashes, userinfo, custom ports, and raw/encoded path traversal.
 */
export function isValidReleaseAssetUrl(rawUrl) {
  if (typeof rawUrl !== "string") return false;
  const trimmed = rawUrl.trim();
  if (!trimmed || trimmed.length > 1024) return false;
  if (/[\\\s\x00-\x1f\x7f]/.test(trimmed)) return false;
  if (/(?:%2e|%2f|%5c)/i.test(trimmed)) return false;
  if (/(?:^|[/?#])\.\.?(?=$|[/?#])/.test(trimmed)) return false;
  let parsed;
  try {
    parsed = new URL(trimmed);
  } catch {
    return false;
  }
  if (
    parsed.protocol !== "https:" ||
    parsed.origin !== "https://github.com" ||
    parsed.port ||
    parsed.username ||
    parsed.password
  ) {
    return false;
  }
  if (!parsed.pathname.startsWith(RELEASE_DOWNLOAD_PATH_PREFIX)) return false;
  const rest = parsed.pathname.slice(RELEASE_DOWNLOAD_PATH_PREFIX.length);
  if (!rest || rest.startsWith("/")) return false;
  const segments = rest.split("/");
  for (const seg of segments) {
    if (!seg || seg === "." || seg === "..") return false;
    let cur = seg;
    for (let round = 0; round < 3; round += 1) {
      if (/(?:%2e|%2f|%5c)/i.test(cur)) return false;
      let next;
      try {
        next = decodeURIComponent(cur);
      } catch {
        return false;
      }
      if (!next || next === "." || next === ".." || next.includes("/") || next.includes("\\")) {
        return false;
      }
      if (next === cur) break;
      cur = next;
    }
  }
  return true;
}

const MAX_UNSPECIFIED_RATE_LIMITS = 4;
const MANUAL_DEDUPE_MS = 5000;
const DEFAULT_PLUGIN_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

const digits = /^\d+$/;
const order = (a, b) => (a === b ? 0 : a > b ? 1 : -1);
const numericOrder = (a, b) => order(a.length, b.length) || order(a, b);

/**
 * Parse a SemVer 2.0 version string (with optional leading `v`).
 * Rejects leading-zero numeric pre-release identifiers.
 */
export function parseVersion(value) {
  if (typeof value !== "string") return null;
  const match =
    /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$/.exec(
      value.trim()
    );
  if (!match) return null;
  const pre = match[4] ? match[4].split(".") : [];
  if (pre.some((id) => /^0\d+$/.test(id))) return null;
  return {
    core: match.slice(1, 4),
    pre,
    version: match[0].replace(/^v/, "")
  };
}

/**
 * Compare two SemVer strings: returns -1, 0, 1, or null if either is invalid.
 */
export function compareVersions(a, b) {
  const left = parseVersion(a);
  const right = parseVersion(b);
  if (!left || !right) return null;
  for (let i = 0; i < 3; i++) {
    const cmp = numericOrder(left.core[i], right.core[i]);
    if (cmp) return cmp;
  }
  if (!left.pre.length || !right.pre.length) {
    return order(!left.pre.length, !right.pre.length);
  }
  for (let i = 0; i < Math.min(left.pre.length, right.pre.length); i++) {
    const x = left.pre[i];
    const y = right.pre[i];
    const xn = digits.test(x);
    const yn = digits.test(y);
    const cmp = xn && yn ? numericOrder(x, y) : xn !== yn ? order(yn, xn) : order(x, y);
    if (cmp) return cmp;
  }
  return order(left.pre.length, right.pre.length);
}

/**
 * Read normalized version from plugin.json or package.json under pluginRoot.
 */
export function readLocalVersion(pluginRoot = DEFAULT_PLUGIN_ROOT) {
  for (const filename of ["plugin.json", "package.json"]) {
    try {
      const raw = readFileSync(path.join(pluginRoot, filename), "utf8").replace(/^\uFEFF/, "");
      const parsed = JSON.parse(raw);
      const normalized = parseVersion(parsed?.version)?.version;
      if (normalized) return normalized;
    } catch {
      // Try next manifest file
    }
  }
  return "";
}

function getRetryAt(headers, currentNow) {
  const readDeadline = (name, offset = 0) => {
    const seconds = getHeader(headers, name);
    if (!seconds || !/^\d+$/.test(seconds.trim())) return 0;
    const deadline = offset + Number(seconds.trim()) * 1000;
    return deadline > currentNow && Number.isFinite(new Date(deadline).getTime()) ? deadline : 0;
  };
  const retryAt = readDeadline("retry-after", currentNow);
  const resetAt = getHeader(headers, "x-ratelimit-remaining") === "0" ? readDeadline("x-ratelimit-reset") : 0;
  return Math.max(retryAt, resetAt) || null;
}

/**
 * Select the published release npm-pack .tgz asset when GitHub provides a valid SHA-256 digest.
 */
export function selectReleasePackageAsset(assets, version) {
  if (!Array.isArray(assets) || !version) return null;
  const expectedName = `agy-dart-${version}.tgz`;
  for (const asset of assets) {
    if (!asset || asset.name !== expectedName) continue;
    const url = typeof asset.browser_download_url === "string" ? asset.browser_download_url.trim() : "";
    if (!isValidReleaseAssetUrl(url)) continue;
    const digest = typeof asset.digest === "string" ? asset.digest.trim() : "";
    const match = /^sha256:([0-9a-f]{64})$/i.exec(digest);
    if (!match) continue;
    return {
      assetName: expectedName,
      assetUrl: new URL(url).href,
      assetSha256: match[1].toLowerCase()
    };
  }
  return null;
}

function makeFetchGuardError(code, message) {
  const err = new Error(message || code);
  err.code = code;
  return err;
}

function assertApprovedFetchUrl(rawUrl, allowedHosts, baseUrl) {
  if (typeof rawUrl !== "string" || !rawUrl.trim()) {
    throw makeFetchGuardError("AGY_DART_UNSAFE_REDIRECT", "Empty redirect URL");
  }
  let parsed;
  try {
    parsed = baseUrl ? new URL(rawUrl, baseUrl) : new URL(rawUrl);
  } catch {
    throw makeFetchGuardError("AGY_DART_UNSAFE_REDIRECT", "Malformed redirect URL");
  }
  if (
    parsed.protocol !== "https:" ||
    !allowedHosts.has(parsed.hostname) ||
    parsed.port ||
    parsed.username ||
    parsed.password
  ) {
    throw makeFetchGuardError("AGY_DART_UNSAFE_REDIRECT", `Disallowed host or protocol: ${parsed.origin}`);
  }
  return parsed.href;
}

export async function readBoundedJsonResponse(res, maxBytes, signal) {
  const declaredLen = Number(getHeader(res.headers, "content-length"));
  if (Number.isFinite(declaredLen) && declaredLen > maxBytes) {
    void res.body?.cancel?.().catch(() => {});
    throw makeFetchGuardError("AGY_DART_BODY_TOO_LARGE", `Response exceeds ${maxBytes} bytes`);
  }

  if (res.body && typeof res.body.getReader === "function") {
    const chunks = [];
    let total = 0;
    const reader = res.body.getReader();
    try {
      while (true) {
        signal?.throwIfAborted?.();
        const { value, done } = await reader.read();
        if (done) {
          const text = Buffer.concat(chunks, total).toString("utf8");
          return JSON.parse(text);
        }
        total += value.byteLength;
        if (total > maxBytes) {
          throw makeFetchGuardError("AGY_DART_BODY_TOO_LARGE", `Response exceeds ${maxBytes} bytes`);
        }
        chunks.push(Buffer.from(value));
      }
    } catch (err) {
      void reader.cancel?.().catch(() => {});
      throw err;
    } finally {
      reader.releaseLock?.();
    }
  }

  if (typeof res.arrayBuffer === "function") {
    const buf = Buffer.from(await res.arrayBuffer());
    if (buf.byteLength > maxBytes) {
      throw makeFetchGuardError("AGY_DART_BODY_TOO_LARGE", `Response exceeds ${maxBytes} bytes`);
    }
    return JSON.parse(buf.toString("utf8"));
  }

  if (typeof res.text === "function") {
    const text = await res.text();
    if (Buffer.byteLength(text, "utf8") > maxBytes) {
      throw makeFetchGuardError("AGY_DART_BODY_TOO_LARGE", `Response exceeds ${maxBytes} bytes`);
    }
    return JSON.parse(text);
  }

  const parsed = await res.json();
  if (parsed !== null && parsed !== undefined) {
    const serializedBytes = Buffer.byteLength(JSON.stringify(parsed), "utf8");
    if (serializedBytes > maxBytes) {
      throw makeFetchGuardError("AGY_DART_BODY_TOO_LARGE", `Response exceeds ${maxBytes} bytes`);
    }
  }
  return parsed;
}

export async function fetchAllowlistedResponse(
  startUrl,
  { fetchImpl, headers, signal, allowedHosts, maxRedirects = 0 } = {}
) {
  let currentUrl = assertApprovedFetchUrl(startUrl, allowedHosts);
  for (let hop = 0; hop <= maxRedirects; hop += 1) {
    const res = await fetchImpl(currentUrl, {
      headers,
      redirect: maxRedirects > 0 ? "manual" : "error",
      signal
    });
    if (res?.url) {
      try {
        assertApprovedFetchUrl(res.url, allowedHosts);
      } catch (err) {
        void res.body?.cancel?.().catch(() => {});
        throw err;
      }
    }
    if (REDIRECT_STATUSES.has(res?.status)) {
      void res.body?.cancel?.().catch(() => {});
      if (hop >= maxRedirects) {
        throw makeFetchGuardError("AGY_DART_UNSAFE_REDIRECT", "Too many redirects");
      }
      currentUrl = assertApprovedFetchUrl(getHeader(res.headers, "location"), allowedHosts, currentUrl);
      continue;
    }
    return res;
  }
  throw makeFetchGuardError("AGY_DART_UNSAFE_REDIRECT", "Too many redirects");
}

/**
 * Fetch a static latest.json manifest containing an unconditionally Ed25519-verified `islandWinX64`
 * entry across ordered manifest candidates (CN mirrors -> jsDelivr -> raw.githubusercontent.com).
 * Never queries unsigned GitHub API responses, and continues past stale mirrors/CDNs whose
 * `latestVersion` does not match `currentVersion` or that lack a verified `islandWinX64` entry.
 */
export async function fetchSignedIslandManifest({
  currentVersion = "",
  source = "auto",
  lang = "zh",
  fetchImpl = (...args) => fetch(...args),
  publicKeyPem = RELEASE_MANIFEST_PUBLIC_KEY_PEM,
  expectedKeyId = RELEASE_MANIFEST_KEY_ID,
  timeoutMs = 5000
} = {}) {
  const rawCurrent = typeof currentVersion === "string" ? currentVersion.trim() : "";
  const parsedCurrent = rawCurrent ? parseVersion(rawCurrent) : null;
  if (rawCurrent && !parsedCurrent) {
    return { ok: false, reason: "invalidCurrentVersion", currentVersion: rawCurrent };
  }
  const targetVersion = parsedCurrent ? parsedCurrent.version : "";

  const candidates = buildVersionCheckCandidates({
    source,
    lang,
    useStaticManifest: true
  }).filter((candidate) => candidate.kind === "manifest");

  let lastReason = "network";
  let observedLatestVersion = "";

  for (const candidate of candidates) {
    const signal = AbortSignal.timeout(timeoutMs);
    try {
      const res = await fetchAllowlistedResponse(candidate.url, {
        fetchImpl,
        headers: {
          Accept: "application/json",
          "User-Agent": "agy-dart"
        },
        signal,
        allowedHosts: MANIFEST_ALLOWED_HOSTS,
        maxRedirects: MAX_MANIFEST_REDIRECTS
      });
      if (!res.ok) {
        void res.body?.cancel?.().catch(() => {});
        lastReason = res.status === 404 ? "noRelease" : "http";
        continue;
      }
      const data = await readBoundedJsonResponse(res, MAX_MANIFEST_BYTES, signal);
      const parsed = parseStaticReleaseManifest(data, {
        requireSignature: true,
        publicKeyPem,
        expectedKeyId
      });
      if (!parsed) {
        lastReason = "invalidRelease";
        continue;
      }
      if (
        !observedLatestVersion ||
        compareVersions(parsed.latestVersion, observedLatestVersion) > 0
      ) {
        observedLatestVersion = parsed.latestVersion;
      }
      if (targetVersion && parsed.latestVersion !== targetVersion) {
        lastReason = "versionMismatch";
        continue;
      }
      if (!parsed.islandWinX64) {
        lastReason = "noIslandAsset";
        continue;
      }
      return {
        ok: true,
        latestVersion: parsed.latestVersion,
        releaseTag: parsed.releaseTag,
        releaseUrl: parsed.releaseUrl,
        islandWinX64: parsed.islandWinX64,
        sourceUrl: candidate.url
      };
    } catch (err) {
      lastReason =
        signal.aborted || err?.name === "TimeoutError" || err?.name === "AbortError"
          ? "timeout"
          : err?.code === "AGY_DART_UNSAFE_REDIRECT"
            ? "redirect"
            : err?.code === "AGY_DART_BODY_TOO_LARGE"
              ? "size"
              : err instanceof SyntaxError
                ? "invalidRelease"
                : "network";
    }
  }

  return {
    ok: false,
    reason: lastReason,
    ...(targetVersion ? { currentVersion: targetVersion } : {}),
    ...(observedLatestVersion ? { latestVersion: observedLatestVersion } : {})
  };
}

/**
 * Create a rate-limit-aware, single-flight GitHub Releases version checker.
 */
export function createVersionChecker({
  getCurrentVersion = () => readLocalVersion(),
  getUpdateSource = () => "auto",
  getLang = () => "zh",
  useStaticManifest = false,
  manifestPublicKeyPem = RELEASE_MANIFEST_PUBLIC_KEY_PEM,
  manifestExpectedKeyId = RELEASE_MANIFEST_KEY_ID,
  fetchImpl = (...args) => fetch(...args),
  now = Date.now,
  successTtlMs = 6 * 60 * 60_000,
  failureTtlMs = 30 * 60_000,
  timeoutMs = 5000
} = {}) {
  let cached = null;
  let cachedSourceKey = "";
  let nextAutoAt = 0;
  let manualReuseUntil = 0;
  let inFlight = null;
  let unspecifiedRateLimits = 0;

  async function load(currentVersion, { mode = "manual", source, lang } = {}) {
    const makeResult = (status, fields = {}) => ({
      ok: status !== "error",
      status,
      currentVersion,
      ...fields
    });
    const makeError = (reason, fields = {}) => makeResult("error", { reason, ...fields });
    const candidates = buildVersionCheckCandidates({
      source: source ?? getUpdateSource?.() ?? "auto",
      lang: lang ?? getLang?.() ?? "zh",
      useStaticManifest
    });

    let lastError = null;
    let fallbackCurrent = null;
    const recordFallbackCurrent = (parsed) => {
      const next = makeResult("current", {
        latestVersion: parsed.latestVersion,
        releaseTag: parsed.releaseTag,
        releaseUrl: parsed.releaseUrl,
        ...(parsed.islandWinX64 ? { islandWinX64: parsed.islandWinX64 } : {})
      });
      if (
        !fallbackCurrent ||
        compareVersions(parsed.latestVersion, fallbackCurrent.latestVersion) > 0 ||
        (compareVersions(parsed.latestVersion, fallbackCurrent.latestVersion) === 0 &&
          !fallbackCurrent.islandWinX64 &&
          next.islandWinX64)
      ) {
        fallbackCurrent = next;
      }
    };

    for (const candidate of candidates) {
      const signal = AbortSignal.timeout(timeoutMs);
      try {
        if (candidate.kind === "manifest") {
          // Older clients need main/latest.json to discover this bridge. Keep the
          // island checker on that feed and use a separate signed plugin feed here.
          const manifestUrl = currentVersion === GO_BRIDGE_VERSION
            ? candidate.url.replace(/\/latest\.json$/, "/go-v2/latest.json")
            : candidate.url;
          const res = await fetchAllowlistedResponse(manifestUrl, {
            fetchImpl,
            headers: {
              Accept: "application/json",
              "User-Agent": "agy-dart"
            },
            signal,
            allowedHosts: MANIFEST_ALLOWED_HOSTS,
            maxRedirects: MAX_MANIFEST_REDIRECTS
          });
          if (!res.ok) {
            void res.body?.cancel?.().catch(() => {});
            lastError = makeError(res.status === 404 ? "noRelease" : "http", { httpStatus: res.status });
            continue;
          }
          const data = await readBoundedJsonResponse(res, MAX_MANIFEST_BYTES, signal);
          const parsed = parseStaticReleaseManifest(data, {
            requireSignature: true,
            publicKeyPem: manifestPublicKeyPem,
            expectedKeyId: manifestExpectedKeyId
          });
          if (!parsed) {
            lastError = makeError("invalidRelease");
            continue;
          }
          const isNewer = compareVersions(parsed.latestVersion, currentVersion) > 0;
          if (isNewer) {
            return makeResult("update", parsed);
          }
          if (mode === "manual" && candidate.staleProne) {
            recordFallbackCurrent(parsed);
            continue;
          }
          return makeResult("current", {
            latestVersion: parsed.latestVersion,
            releaseTag: parsed.releaseTag,
            releaseUrl: parsed.releaseUrl,
            ...(parsed.islandWinX64 ? { islandWinX64: parsed.islandWinX64 } : {})
          });
        }

        const res = await fetchAllowlistedResponse(candidate.url, {
          fetchImpl,
          headers: {
            Accept: "application/vnd.github+json",
            "User-Agent": "agy-dart"
          },
          signal,
          allowedHosts: GITHUB_API_ALLOWED_HOSTS,
          maxRedirects: 0
        });
        if (!res.ok) {
          if (fallbackCurrent) {
            void res.body?.cancel?.().catch(() => {});
            return fallbackCurrent;
          }
          if (
            res.status === 429 ||
            (res.status === 403 &&
              (getHeader(res.headers, "retry-after") ||
                getHeader(res.headers, "x-ratelimit-remaining") === "0" ||
                /\bsecondary rate limit\b/i.test(
                  (await readBoundedJsonResponse(res, MAX_MANIFEST_BYTES, signal).catch(() => null))?.message || ""
                )))
          ) {
            void res.body?.cancel?.().catch(() => {});
            return makeError("rateLimit", { retryAt: getRetryAt(res.headers, now()) });
          }
          void res.body?.cancel?.().catch(() => {});
          if (res.status === 404) return makeError("noRelease");
          return makeError("http", { httpStatus: res.status });
        }

        const data = await readBoundedJsonResponse(res, MAX_GITHUB_API_BYTES, signal);
        const latest = parseVersion(data?.tag_name);
        if (!latest || latest.pre.length > 0 || data?.draft || data?.prerelease) {
          return fallbackCurrent || makeError("invalidRelease");
        }
        const releaseTag = data.tag_name.trim();
        const releaseUrl = `${RELEASES_URL}/tag/${encodeURIComponent(releaseTag)}`;
        const isNewer = compareVersions(latest.version, currentVersion) > 0;
        const pkgAsset = selectReleasePackageAsset(data?.assets, latest.version);
        if (isNewer) {
          return makeResult("update", {
            latestVersion: latest.version,
            releaseTag,
            releaseUrl,
            publishedAt: typeof data?.published_at === "string" ? data.published_at : "",
            ...(pkgAsset ? pkgAsset : {})
          });
        }
        return makeResult("current", {
          latestVersion: latest.version,
          releaseTag,
          releaseUrl
        });
      } catch (err) {
        const reason =
          signal.aborted || err?.name === "TimeoutError" || err?.name === "AbortError"
            ? "timeout"
            : err?.code === "AGY_DART_UNSAFE_REDIRECT"
              ? "redirect"
              : err?.code === "AGY_DART_BODY_TOO_LARGE"
                ? "size"
                : err instanceof SyntaxError
                  ? "invalidRelease"
                  : "network";
        lastError = makeError(reason);
        if (candidate.kind === "githubApi") {
          return fallbackCurrent || lastError;
        }
      }
    }
    return fallbackCurrent || lastError || makeError("network");
  }

  return async function check(mode = "manual", { fresh = false, source, lang } = {}) {
    const currentVersion = String(getCurrentVersion?.() || "").trim();
    if (mode !== "manual" && mode !== "auto") {
      return { ok: false, status: "error", currentVersion, reason: "invalidMode" };
    }
    const automatic = mode === "auto";
    if (!parseVersion(currentVersion)) {
      return automatic
        ? { ok: true, status: "idle", currentVersion }
        : { ok: false, status: "error", currentVersion, reason: "localVersion" };
    }

    const effectiveSource = resolveEffectiveUpdateSource(
      source ?? getUpdateSource?.() ?? "auto",
      lang ?? getLang?.() ?? "zh"
    );
    const sourceChanged = Boolean(cachedSourceKey && cachedSourceKey !== effectiveSource);
    if (sourceChanged) {
      cached = null;
      manualReuseUntil = 0;
    }

    if (
      cached?.reason === "rateLimit" &&
      (now() < cached.retryAt || (automatic && unspecifiedRateLimits >= MAX_UNSPECIFIED_RATE_LIMITS))
    ) {
      return automatic ? { ok: true, status: "idle", currentVersion } : cached;
    }

    const dedupeManual = !automatic && !fresh;
    if (
      dedupeManual &&
      !inFlight &&
      cached &&
      cached.status !== "error" &&
      cached.currentVersion === currentVersion &&
      now() < manualReuseUntil
    ) {
      return cached;
    }

    const shouldFetch =
      !inFlight &&
      (!automatic || !cached || cached.currentVersion !== currentVersion || now() >= nextAutoAt);

    if (shouldFetch) {
      inFlight = load(currentVersion, { mode, source, lang })
        .then((value) => {
          unspecifiedRateLimits =
            value.reason === "rateLimit" && value.retryAt === null
              ? Math.min(unspecifiedRateLimits + 1, MAX_UNSPECIFIED_RATE_LIMITS)
              : 0;
          let normalized = value;
          if (value.reason === "rateLimit") {
            const retryAt = value.retryAt ?? now() + 60_000 * 2 ** (unspecifiedRateLimits - 1);
            normalized = { ...value, retryAt };
          }
          cached = normalized;
          cachedSourceKey = effectiveSource;
          nextAutoAt =
            normalized.retryAt ?? now() + (normalized.status === "error" ? failureTtlMs : successTtlMs);
          return normalized;
        })
        .finally(() => {
          inFlight = null;
        });
    }

    const value = await (inFlight || cached);
    if (dedupeManual && value.status !== "error") {
      manualReuseUntil = now() + MANUAL_DEDUPE_MS;
    }
    if (automatic && value.status === "error") {
      return { ok: true, status: "idle", currentVersion };
    }
    return value;
  };
}
