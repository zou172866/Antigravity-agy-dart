import assert from "node:assert/strict";
import { createHash, generateKeyPairSync, sign as signBytes } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import {
  buildReleaseManifestSigningPayload,
  buildVersionCheckCandidates,
  CN_MIRROR_PREFIXES,
  createVersionChecker,
  LATEST_MANIFEST_JSDELIVR_URL,
  LATEST_MANIFEST_RAW_URL,
  LATEST_RELEASE_API,
  RELEASE_MANIFEST_KEY_ID,
  RELEASE_MANIFEST_SIGNATURE_ALG,
  REPO
} from "../sidecars/dashboard/version-check.mjs";
import {
  buildDownloadCandidates,
  downloadArchiveWithFallback
} from "../sidecars/dashboard/update-archive.mjs";
import { createPluginUpdater } from "../sidecars/dashboard/version-update.mjs";
import { createUpdateCoordinator } from "../sidecars/dashboard/update-coordinator.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const APP_JS_PATH = path.resolve(__dirname, "../sidecars/dashboard/ui/app.js");

const TEST_KEYPAIR = generateKeyPairSync("ed25519");
const TEST_MANIFEST_PUBLIC_KEY_PEM = TEST_KEYPAIR.publicKey.export({ type: "spki", format: "pem" });

function signTestManifest(manifest) {
  const payload = buildReleaseManifestSigningPayload(manifest);
  assert.ok(payload, "Test manifest must produce a canonical signing payload");
  return {
    ...manifest,
    signatureAlg: RELEASE_MANIFEST_SIGNATURE_ALG,
    signatureKeyId: RELEASE_MANIFEST_KEY_ID,
    signature: signBytes(null, Buffer.from(payload, "utf8"), TEST_KEYPAIR.privateKey).toString("base64")
  };
}

test("agy-dart multi-source static manifest: CN short-cache mirrors precede jsDelivr, zero GitHub API calls on hit, and SHA-256 fallback", async () => {
  const cnCandidates = buildVersionCheckCandidates({ source: "auto", lang: "zh-CN", useStaticManifest: true });
  assert.equal(cnCandidates[0].url, `${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`);
  assert.equal(cnCandidates[1].url, `${CN_MIRROR_PREFIXES[1]}${LATEST_MANIFEST_RAW_URL}`);
  assert.equal(cnCandidates[2].url, LATEST_MANIFEST_JSDELIVR_URL);
  assert.equal(cnCandidates[2].staleProne, true);
  assert.equal(cnCandidates[3].url, LATEST_MANIFEST_RAW_URL);
  assert.equal(cnCandidates[cnCandidates.length - 1].url, LATEST_RELEASE_API);

  const enCandidates = buildVersionCheckCandidates({ source: "auto", lang: "en-US", useStaticManifest: true });
  assert.equal(enCandidates[0].url, LATEST_MANIFEST_RAW_URL);
  assert.equal(enCandidates[1].url, LATEST_MANIFEST_JSDELIVR_URL);
  assert.equal(enCandidates[1].staleProne, true);
  assert.equal(enCandidates[enCandidates.length - 1].url, LATEST_RELEASE_API);

  const sha = createHash("sha256").update(Buffer.from("valid-tgz-bytes")).digest("hex");
  const seenUrls = [];
  const primaryCnManifestUrl = `${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`;
  const checker = createVersionChecker({
    getCurrentVersion: () => "1.13.1",
    useStaticManifest: true,
    manifestPublicKeyPem: TEST_MANIFEST_PUBLIC_KEY_PEM,
    fetchImpl: async (url) => {
      seenUrls.push(url);
      if (url === primaryCnManifestUrl) {
        return {
          ok: true,
          status: 200,
          headers: new Map(),
          json: async () =>
            signTestManifest({
              version: "1.13.2",
              tag: "v1.13.2",
              assetName: "agy-dart-1.13.2.tgz",
              assetUrl: `https://github.com/${REPO}/releases/download/v1.13.2/agy-dart-1.13.2.tgz`,
              assetSha256: sha,
              assetFormat: "tgz"
            })
        };
      }
      throw new Error(`unexpected url: ${url}`);
    }
  });
  const res = await checker("manual", { fresh: true, source: "auto", lang: "zh" });
  assert.equal(res.status, "update");
  assert.equal(res.latestVersion, "1.13.2");
  assert.deepEqual(seenUrls, [primaryCnManifestUrl]);

  const officialUrl = `https://github.com/${REPO}/releases/download/v1.13.2/agy-dart-1.13.2.tgz`;
  const dlCandidates = buildDownloadCandidates(officialUrl, { source: "cn", lang: "zh" });
  assert.ok(dlCandidates[0].startsWith("https://ghfast.top/"));
  assert.equal(dlCandidates[dlCandidates.length - 1], officialUrl);

  const dlSeen = [];
  const buf = await downloadArchiveWithFallback(officialUrl, {
    source: "cn",
    lang: "zh",
    expectedSha256: sha,
    fetchImpl: async (url) => {
      dlSeen.push(url);
      if (dlSeen.length === 1) {
        return { ok: true, status: 200, headers: new Map(), arrayBuffer: async () => Buffer.from("tampered") };
      }
      return { ok: true, status: 200, headers: new Map(), arrayBuffer: async () => Buffer.from("valid-tgz-bytes") };
    }
  });
  assert.equal(buf.toString(), "valid-tgz-bytes");
  assert.equal(dlSeen.length, 2);
});

test("manual check does not short-circuit on stale jsDelivr current manifest and discovers newer upstream release", async () => {
  const sha = createHash("sha256").update(Buffer.from("v1.18.2-tgz")).digest("hex");
  const seenUrls = [];
  const checker = createVersionChecker({
    getCurrentVersion: () => "1.17.0",
    useStaticManifest: true,
    manifestPublicKeyPem: TEST_MANIFEST_PUBLIC_KEY_PEM,
    fetchImpl: async (url) => {
      seenUrls.push(url);
      if (url.startsWith(CN_MIRROR_PREFIXES[0]) || url.startsWith(CN_MIRROR_PREFIXES[1])) {
        throw new Error("mirror down");
      }
      if (url === LATEST_MANIFEST_JSDELIVR_URL) {
        return {
          ok: true,
          status: 200,
          headers: new Map(),
          json: async () =>
            signTestManifest({
              version: "1.17.0",
              tag: "v1.17.0",
              assetName: "agy-dart-1.17.0.tgz",
              assetUrl: `https://github.com/${REPO}/releases/download/v1.17.0/agy-dart-1.17.0.tgz`,
              assetSha256: sha,
              assetFormat: "tgz"
            })
        };
      }
      if (url === LATEST_MANIFEST_RAW_URL) {
        return {
          ok: true,
          status: 200,
          headers: new Map(),
          json: async () =>
            signTestManifest({
              version: "1.18.2",
              tag: "v1.18.2",
              assetName: "agy-dart-1.18.2.tgz",
              assetUrl: `https://github.com/${REPO}/releases/download/v1.18.2/agy-dart-1.18.2.tgz`,
              assetSha256: sha,
              assetFormat: "tgz"
            })
        };
      }
      throw new Error(`unexpected url: ${url}`);
    }
  });

  const res = await checker("manual", { fresh: true, source: "cn", lang: "zh" });
  assert.equal(res.status, "update");
  assert.equal(res.latestVersion, "1.18.2");
  assert.deepEqual(seenUrls, [
    `${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`,
    `${CN_MIRROR_PREFIXES[1]}${LATEST_MANIFEST_RAW_URL}`,
    LATEST_MANIFEST_JSDELIVR_URL,
    LATEST_MANIFEST_RAW_URL
  ]);
});

test("manual check gracefully falls back to jsDelivr current manifest when downstream official endpoints fail", async () => {
  const sha = createHash("sha256").update(Buffer.from("v1.18.2-tgz")).digest("hex");
  const seenUrls = [];
  const checker = createVersionChecker({
    getCurrentVersion: () => "1.18.2",
    useStaticManifest: true,
    manifestPublicKeyPem: TEST_MANIFEST_PUBLIC_KEY_PEM,
    fetchImpl: async (url) => {
      seenUrls.push(url);
      if (url === LATEST_MANIFEST_JSDELIVR_URL) {
        return {
          ok: true,
          status: 200,
          headers: new Map(),
          json: async () =>
            signTestManifest({
              version: "1.18.2",
              tag: "v1.18.2",
              assetName: "agy-dart-1.18.2.tgz",
              assetUrl: `https://github.com/${REPO}/releases/download/v1.18.2/agy-dart-1.18.2.tgz`,
              assetSha256: sha,
              assetFormat: "tgz"
            })
        };
      }
      throw new Error("unreachable");
    }
  });

  const res = await checker("manual", { fresh: true, source: "cn", lang: "zh" });
  assert.equal(res.ok, true);
  assert.equal(res.status, "current");
  assert.equal(res.latestVersion, "1.18.2");
  assert.deepEqual(seenUrls, [
    `${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`,
    `${CN_MIRROR_PREFIXES[1]}${LATEST_MANIFEST_RAW_URL}`,
    LATEST_MANIFEST_JSDELIVR_URL,
    LATEST_MANIFEST_RAW_URL,
    LATEST_RELEASE_API
  ]);
});

test("dashboard runPluginUpdate forwards update source and UI lang to /api/update", () => {
  const appSource = fs.readFileSync(APP_JS_PATH, "utf8");
  const fnMatch = /async function runPluginUpdate\(\)[\s\S]*?apiFetch\('\/api\/update',\s*\{[\s\S]*?\}\);/.exec(appSource);
  assert.ok(fnMatch, "Expected runPluginUpdate calling /api/update in app.js");
  assert.match(fnMatch[0], /getSavedUpdateSource\(\)/);
  assert.match(fnMatch[0], /payload\.lang\s*=/);
  assert.match(fnMatch[0], /JSON\.stringify\(payload\)/);
});

test("createPluginUpdater defaultSource/getDefaultLang activates CN mirror download fallback and respects explicit source override", async () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "agy-mirror-upd-"));
  try {
    const pluginsDir = path.join(tmpDir, "plugins");
    const root = path.join(pluginsDir, "agy-dart");
    const sidecarDir = path.join(root, "sidecars", "dashboard");
    fs.mkdirSync(sidecarDir, { recursive: true });
    fs.writeFileSync(path.join(root, "plugin.json"), JSON.stringify({ name: "agy-dart", version: "1.17.0" }));
    fs.writeFileSync(path.join(sidecarDir, "sidecar.json"), JSON.stringify({ name: "dashboard" }));

    const sha = createHash("sha256").update(Buffer.from("dummy-release")).digest("hex");
    const officialAssetUrl = `https://github.com/${REPO}/releases/download/v1.18.2/agy-dart-1.18.2.tgz`;
    const seenCheckOpts = [];
    const seenDownloadUrls = [];

    const updater = createPluginUpdater({
      sidecarDirectory: sidecarDir,
      pluginsDirectory: pluginsDir,
      defaultSource: "auto",
      getDefaultLang: () => "zh",
      checkVersion: async (_mode, opts) => {
        seenCheckOpts.push(opts);
        return {
          ok: true,
          status: "update",
          currentVersion: "1.17.0",
          latestVersion: "1.18.2",
          releaseTag: "v1.18.2",
          releaseUrl: `https://github.com/${REPO}/releases/tag/v1.18.2`,
          assetName: "agy-dart-1.18.2.tgz",
          assetUrl: officialAssetUrl,
          assetSha256: sha
        };
      },
      downloadOptions: {
        fetchImpl: async (url) => {
          seenDownloadUrls.push(url);
          return { ok: false, status: 503, headers: new Map() };
        }
      }
    });

    // 1. Omitting source/lang uses defaultSource='auto' + lang='zh' -> CN mirror download order
    const cnRes = await updater("1.18.2");
    assert.equal(cnRes.status, "error");
    assert.equal(cnRes.reason, "download");
    assert.deepEqual(seenCheckOpts[0], { fresh: true, source: "auto", lang: "zh" });
    assert.deepEqual(seenDownloadUrls, [
      `https://ghfast.top/${officialAssetUrl}`,
      `https://gh-proxy.com/${officialAssetUrl}`,
      officialAssetUrl
    ]);

    // 2. Explicit source='official' overrides default and checks/downloads official first
    seenDownloadUrls.length = 0;
    const offRes = await updater("1.18.2", { source: "official", lang: "zh" });
    assert.equal(offRes.status, "error");
    assert.equal(offRes.reason, "download");
    assert.deepEqual(seenCheckOpts[1], { fresh: true, source: "official", lang: "zh" });
    assert.deepEqual(seenDownloadUrls, [
      officialAssetUrl,
      `https://ghfast.top/${officialAssetUrl}`,
      `https://gh-proxy.com/${officialAssetUrl}`
    ]);

    // 3. Coordinator forwards source/lang from /api/update payload cleanly
    const forwarded = [];
    const coord = createUpdateCoordinator({
      sidecarDirectory: sidecarDir,
      getRuntimeStore: () => null,
      getPackageVersion: () => "1.17.0",
      invalidateVersionCache: () => {}
    });
    const coordRes = await coord.handlePluginUpdate(
      { version: "1.18.2", source: "cn", lang: "zh" },
      async (ver, opts) => {
        forwarded.push({ ver, opts });
        return { ok: true, status: "updated", previousVersion: "1.17.0", version: ver, releaseUrl: "" };
      }
    );
    assert.equal(coordRes.status, "updated");
    assert.deepEqual(forwarded, [{ ver: "1.18.2", opts: { source: "cn", lang: "zh" } }]);

    // 4. Throwing getDefaultLang degrades cleanly without turning into an install error
    const safeUpdater = createPluginUpdater({
      sidecarDirectory: sidecarDir,
      pluginsDirectory: pluginsDir,
      defaultSource: "auto",
      getDefaultLang: () => {
        throw new Error("SQLITE_BUSY");
      },
      checkVersion: async () => ({
        ok: true,
        status: "update",
        currentVersion: "1.17.0",
        latestVersion: "1.18.2",
        releaseTag: "v1.18.2",
        releaseUrl: `https://github.com/${REPO}/releases/tag/v1.18.2`,
        assetName: "agy-dart-1.18.2.tgz",
        assetUrl: officialAssetUrl,
        assetSha256: sha
      }),
      downloadOptions: {
        fetchImpl: async () => ({ ok: false, status: 503, headers: new Map() })
      }
    });
    const safeRes = await safeUpdater("1.18.2");
    assert.equal(safeRes.status, "error");
    assert.equal(safeRes.reason, "download");
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test("createUpdateCoordinator default checker keeps CN mirrors for default uiLang/SQLite errors and honors persisted en", async () => {
  const origFetch = globalThis.fetch;
  const sha = createHash("sha256").update(Buffer.from("v1.18.2-tgz")).digest("hex");
  const makeManifestRes = () => ({
    ok: true,
    status: 200,
    headers: new Map(),
    json: async () =>
      signTestManifest({
        version: "1.18.2",
        tag: "v1.18.2",
        assetName: "agy-dart-1.18.2.tgz",
        assetUrl: `https://github.com/${REPO}/releases/download/v1.18.2/agy-dart-1.18.2.tgz`,
        assetSha256: sha,
        assetFormat: "tgz"
      })
  });

  const runWithStore = async (mockStore) => {
    const seenUrls = [];
    globalThis.fetch = async (url) => {
      seenUrls.push(String(url));
      return makeManifestRes();
    };
    const coord = createUpdateCoordinator({
      sidecarDirectory: path.resolve(__dirname, "../sidecars/dashboard"),
      getRuntimeStore: () => mockStore,
      getExistingRuntimeStore: () => mockStore,
      getPackageVersion: () => "1.17.0",
      invalidateVersionCache: () => {},
      manifestPublicKeyPem: TEST_MANIFEST_PUBLIC_KEY_PEM
    });
    const res = await coord.handleVersionCheck({ mode: "manual", fresh: true }, coord.getDefaultVersionChecker());
    return { res, seenUrls };
  };

  const goManifestUrl = `https://raw.githubusercontent.com/${REPO}/main/go-v2/latest.json`;
  try {
    // 1. Unpersisted default ({ lang: "en", source: "default" }) must still default to CN mirrors
    const defOut = await runWithStore({ getUiLangInfo: () => ({ lang: "en", source: "default" }) });
    assert.equal(defOut.res.ok, true);
    assert.equal(defOut.seenUrls[0], `${CN_MIRROR_PREFIXES[0]}${goManifestUrl}`);

    // 2. Persisted SQLite English ({ lang: "en", source: "sqlite" }) selects official direct first
    const enOut = await runWithStore({ getUiLangInfo: () => ({ lang: "en", source: "sqlite" }) });
    assert.equal(enOut.res.ok, true);
    assert.equal(enOut.seenUrls[0], goManifestUrl);

    // 3. Throwing SQLite store must not throw HTTP 500; falls back cleanly to CN mirrors
    const busyOut = await runWithStore({
      getUiLangInfo: () => {
        throw new Error("SQLITE_BUSY");
      }
    });
    assert.equal(busyOut.res.ok, true);
    assert.equal(busyOut.seenUrls[0], `${CN_MIRROR_PREFIXES[0]}${goManifestUrl}`);
  } finally {
    globalThis.fetch = origFetch;
  }
});
