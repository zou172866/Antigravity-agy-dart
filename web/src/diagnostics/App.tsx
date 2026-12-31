import { useEffect, useRef, useState } from 'preact/hooks';
import {
  createMcpAppClient,
  type HostCapabilities,
  type McpAppClientController,
  type McpAppClientSnapshot,
} from './mcp-app-client';

interface BadgeItem {
  text: string;
  cls?: 'ok' | 'warn' | 'err' | 'info' | 'mono' | '';
}

function fmtBytes(n: unknown): string {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return '0 B';
  if (v < 1024) return `${v} B`;
  if (v < 1024 * 1024) return `${(v / 1024).toFixed(1)} KB`;
  return `${(v / (1024 * 1024)).toFixed(2)} MB`;
}

function fmtNum(n: unknown): string {
  const v = Number(n || 0);
  return Number.isFinite(v) ? v.toLocaleString() : '0';
}

function shortSession(sid: unknown): string {
  const s = String(sid || 'default');
  return s.length > 22 ? `${s.slice(0, 12)}…${s.slice(-6)}` : s;
}

function asRecord(v: unknown): Record<string, unknown> {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}

interface HeaderProps {
  title: string;
  badges: BadgeItem[];
  refreshable: boolean;
  canRefresh: boolean;
  isRefreshing: boolean;
  onRefresh: () => void;
}

function Header({
  title,
  badges,
  refreshable,
  canRefresh,
  isRefreshing,
  onRefresh,
}: HeaderProps) {
  return (
    <div class="hdr">
      <div class="hdr-left">
        <div class="title">{title}</div>
        {badges.map((b, i) => (
          <span key={`${b.text}-${i}`} class={b.cls ? `badge ${b.cls}` : 'badge'}>
            {b.text}
          </span>
        ))}
      </div>
      {refreshable && canRefresh ? (
        <button type="button" class="btn" disabled={isRefreshing} onClick={onRefresh}>
          {isRefreshing ? 'Refreshing…' : 'Refresh'}
        </button>
      ) : null}
    </div>
  );
}

interface StatsViewProps {
  data: Record<string, unknown>;
  canRefresh: boolean;
  isRefreshing: boolean;
  onRefresh: () => void;
}

function StatsView({ data, canRefresh, isRefreshing, onRefresh }: StatsViewProps) {
  const s = asRecord(data.stats);
  const bd = asRecord(s.breakdown);
  const ghost = asRecord(data.ghost);
  const roi = asRecord(data.featureRoi);
  const netRoi = asRecord(data.netRoi);
  const netTracked = Number(netRoi.trackedSessions || 0);
  const netZeroTrigger = Number(netRoi.zeroTriggerSessions || 0);
  const netZeroPct = Number(netRoi.zeroTriggerPct || 0);
  const netCurrentMode = String(netRoi.currentToolLoading || 'fast-eager');
  const netRecMode = String(netRoi.recommendedToolLoading || '');
  const netStandingTax = Number(netRoi.totalStandingTaxTokens || 0);
  const netStandingPerSess = Number(netRoi.standingTaxTokensPerSession || 0);
  const netHonestSaved = Number(netRoi.honestTokensSaved || 0);
  const netSingleTurn = Number(netRoi.netTokensSingleTurn || 0);
  const netShowLazyCallout =
    netRecMode === 'lazy' && netCurrentMode !== 'lazy' && Boolean(netRoi.recommendation);

  const totalRawBytes = Number(s.totalRawBytes || 0);
  const savingsPct = totalRawBytes > 0 && Number.isFinite(s.savingsPercent) ? Number(s.savingsPercent) : null;
  const totalReturnedBytes = Number(s.totalReturnedBytes || 0);
  const ratio = totalRawBytes > 0 ? Math.min(1, Math.max(0, totalReturnedBytes / totalRawBytes)) : 0;

  const kpis: Array<{ label: string; val: string; sub: string }> = [
    {
      label: 'Rough Equivalent',
      val: savingsPct === null ? '--' : `~${fmtNum(s.tokensKeptOut)}`,
      sub: savingsPct === null ? 'No comparable output' : `${fmtBytes(s.keptOutBytes)} net (${Number(s.netBytes || 0)} B)`,
    },
    {
      label: 'Operations',
      val: fmtNum(s.calls),
      sub: `exec:${bd.executions || 0} idx:${bd.indexes || 0} fast:${bd.fastTools || 0} cli:${bd.cliFilters || 0} dedup:${bd.dedups || 0} guard:${bd.interceptions || 0}${Number(bd.legacyCalls || 0) > 0 ? ` legacy:${bd.legacyCalls}` : ''}`,
    },
    {
      label: 'Comparable Output',
      val: fmtBytes(totalRawBytes),
      sub: `Tool replies: ${fmtBytes(totalReturnedBytes)}`,
    },
  ];

  const totalBlocked = Number(ghost.totalBlocked || 0);
  if (totalBlocked > 0) {
    const effPct = Math.round(Number(ghost.evictionEfficiency || 0) * 100);
    kpis.push({
      label: 'Ghost Efficiency',
      val: `${effPct}%`,
      sub: `recalls: ${ghost.ghostRecalls || 0}/${totalBlocked}`,
    });
  }

  const footprintRows = [
    {
      label: 'Baseline output',
      pct: totalRawBytes > 0 ? 100 : 0,
      cls: 'muted',
      val: fmtBytes(totalRawBytes),
    },
    {
      label: 'Tool replies',
      pct: Math.round(ratio * 100),
      cls: 'ok',
      val: fmtBytes(totalReturnedBytes),
    },
  ];

  const featuresObj = asRecord(roi.features);
  const roiEntries = Object.entries(featuresObj)
    .filter(([, v]) => {
      const info = asRecord(v);
      return Number(info.calls || 0) > 0 || Number(info.savedBytes || 0) > 0;
    })
    .sort((a, b) => Number(asRecord(b[1]).savedBytes || 0) - Number(asRecord(a[1]).savedBytes || 0));

  return (
    <>
      <Header
        title="agy-dart Context Stats"
        badges={[
          { text: shortSession(s.sessionId), cls: 'mono' },
          savingsPct === null
            ? { text: 'No data yet', cls: 'info' }
            : { text: `${savingsPct}% saved`, cls: savingsPct >= 50 ? 'ok' : 'info' },
        ]}
        refreshable
        canRefresh={canRefresh}
        isRefreshing={isRefreshing}
        onRefresh={onRefresh}
      />

      <div class="grid">
        {kpis.map((k) => (
          <div key={k.label} class="kpi">
            <div class="kpi-label">{k.label}</div>
            <div class="kpi-val">{k.val}</div>
            <div class="kpi-sub">{k.sub}</div>
          </div>
        ))}
      </div>

      <div class="panel">
        <div class="sec-title">Context Footprint</div>
        {footprintRows.map((r) => (
          <div key={r.label} class="bar-row">
            <span>{r.label}</span>
            <div class="bar-track">
              <div class={`bar-fill ${r.cls}`} style={{ width: `${r.pct}%` }} />
            </div>
            <span class="bar-num">{r.val}</span>
          </div>
        ))}
      </div>

      {ghost.recommendation ? <div class="callout">{String(ghost.recommendation)}</div> : null}

      {netTracked > 0 ? (
        <div class="panel">
          <div class="hdr">
            <div class="sec-title">Net ROI</div>
            <div class="hdr-left">
              <span class={`badge ${netCurrentMode === 'lazy' ? 'ok' : 'info'} mono`}>
                {netCurrentMode}
              </span>
              <span class="badge">
                {`${fmtNum(netZeroTrigger)}/${fmtNum(netTracked)} zero-trigger (${netZeroPct}%)`}
              </span>
            </div>
          </div>
          <div class="grid">
            <div class="kpi">
              <div class="kpi-label">Standing Tax</div>
              <div class="kpi-val">{`${fmtNum(netStandingTax)} tok`}</div>
              <div class="kpi-sub">{`${fmtNum(netStandingPerSess)} tok/window`}</div>
            </div>
            <div class="kpi">
              <div class="kpi-label">Honest Saved</div>
              <div class="kpi-val">{`${fmtNum(netHonestSaved)} tok`}</div>
              <div class="kpi-sub">{`${fmtNum(netRoi.activeSessions || 0)} active sessions`}</div>
            </div>
            <div class="kpi">
              <div class="kpi-label">Net (1-turn)</div>
              <div class="kpi-val">{`${netSingleTurn >= 0 ? '+' : ''}${fmtNum(netSingleTurn)} tok`}</div>
              <div class="kpi-sub">{`rec: ${netRecMode || netCurrentMode}`}</div>
            </div>
          </div>
          {netShowLazyCallout ? <div class="callout">{String(netRoi.recommendation)}</div> : null}
        </div>
      ) : null}

      {roiEntries.length > 0 ? (
        <div class="panel">
          <div class="sec-title">Feature ROI Breakdown</div>
          <table>
            <thead>
              <tr>
                <th>Feature</th>
                <th class="num">Calls</th>
                <th class="num">Saved</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {roiEntries.map(([name, rawInfo]) => {
                const info = asRecord(rawInfo);
                const st = String(info.status || 'active');
                const stCls = st === 'high_roi' ? 'ok' : st === 'low_roi' ? 'warn' : 'info';
                return (
                  <tr key={name}>
                    <td class="mono">{name}</td>
                    <td class="num">{fmtNum(info.calls || 0)}</td>
                    <td class="num">{fmtBytes(info.savedBytes || 0)}</td>
                    <td>
                      <span class={`badge ${stCls}`}>{st}</span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : null}
    </>
  );
}

interface DoctorViewProps {
  data: Record<string, unknown>;
  canRefresh: boolean;
  isRefreshing: boolean;
  onRefresh: () => void;
}

function DoctorView({ data, canRefresh, isRefreshing, onRefresh }: DoctorViewProps) {
  const doc = asRecord(data.doctor);
  const dh = asRecord(doc.health);
  const feat = asRecord(data.features);
  const rg = asRecord(data.readGuard);
  const rd = asRecord(data.readDedup);
  const sm = asRecord(data.safetyMonitor);
  const cfg = asRecord(data.config);
  const pf = asRecord(data.projectFilters);
  const gf = asRecord(data.globalFilters);
  const rt = asRecord(data.runtimes);

  const isHealthy = Boolean(
    doc.allOk === true || doc.ok === true || String(doc.status || '').toUpperCase() === 'HEALTHY'
  );
  const runtimeLabel = [rt.node || rt.go, rt.platform, rt.arch].filter(Boolean).join(' · ');

  const cards = [
    {
      label: 'SQLite Store',
      val: fmtBytes(doc.dbSizeBytes ?? dh.dbSizeBytes ?? 0),
      sub: `${doc.sqliteVersion ? `SQLite ${doc.sqliteVersion}` : `integrity ${doc.integrity || '?'}`} · WAL ${fmtBytes(doc.walSizeBytes ?? dh.walSizeBytes ?? 0)} · schema v${doc.schemaVersion || '?'}`,
    },
    {
      label: 'Read Guard',
      val: String(rg.mode || 'soft'),
      sub: `cutoff ${fmtBytes(rg.sourceCutoffBytes ?? rg.noiseMaxReadBytes ?? 0)} (${rg.sourceCutoffSource || rg.modeSource || 'default'})`,
    },
    {
      label: 'Indexed Data',
      val: `${fmtNum(doc.totalSources ?? doc.sources ?? doc.sourcesCount ?? 0)} src`,
      sub: `${fmtNum(doc.totalEvents ?? doc.events ?? doc.eventsCount ?? 0)} events · ${fmtNum(doc.totalChunksIndexed ?? doc.chunks ?? doc.chunksCount ?? 0)} chunks`,
    },
    {
      label: 'Safety Monitor',
      val: String(sm.status || 'not_detected'),
      sub: `severity: ${String(sm.severity || 'none')}`,
    },
  ];

  const guardMode = String(feat.sensitiveFileGuardMode || 'off');
  const toggles: Array<[string, boolean]> = [
    ['CLI Filter', Boolean(feat.cliFilterEnabled)],
    ['Read Dedup', Boolean(feat.readDedupEnabled)],
    ['Diff Read', Boolean(feat.diffReadEnabled)],
    ['Secret Redaction', Boolean(feat.secretRedactionEnabled)],
    [`Sensitive Guard: ${guardMode}`, Boolean(feat.sensitiveFileGuardMode && guardMode !== 'off')],
    ['Safety Audit', Boolean(feat.safetyAuditEnabled)],
    ['Thinking Burn', Boolean(feat.thinkingBurnAlertEnabled)],
  ];

  const smSeverity = typeof sm.severity === 'string' ? sm.severity : '';
  const showSmCallout = Boolean(smSeverity && smSeverity !== 'none');
  const smSevCls = smSeverity === 'high' || smSeverity === 'critical' ? 'err' : 'warn';
  const smPrimaryMsg =
    (typeof sm.diagnosis === 'string' && sm.diagnosis.trim()) ||
    (typeof sm.summary === 'string' && sm.summary.trim()) ||
    `Safety Monitor status: ${sm.status} (${smSeverity})`;
  const smActionHint =
    typeof sm.recommendedAction === 'string' && sm.recommendedAction.trim()
      ? ` — ${sm.recommendedAction.trim()}`
      : '';

  const overrides = asRecord(cfg.overrides);
  const overrideKeys = Object.keys(overrides);
  const cfgLine = cfg.error
    ? `Config error: ${cfg.error}`
    : `Config: ${cfg.loaded ? 'loaded' : 'defaults'}${overrideKeys.length ? ` (${overrideKeys.length} overrides: ${overrideKeys.join(', ')})` : ''}`;

  const pfLine = pf.error
    ? `Project filters error: ${pf.error}`
    : `Project filters: ${pf.exists ? `${pf.loadedCount || 0} loaded, ${pf.rejectedCount || 0} rejected` : 'none (.agy-dart/filters.json not present)'}`;

  const showGf = Boolean(gf.error || gf.exists);
  const gfLine = gf.error
    ? `Global filters error: ${gf.error}`
    : `Global filters: ${gf.loadedCount || 0} loaded, ${gf.rejectedCount || 0} rejected${gf.sameAsProject ? ' (same as project)' : ''}`;

  const tokPart =
    Number(rd.maxDeltaTokens || 0) > 0 ? ` / ${fmtNum(rd.maxDeltaTokens)} tok` : ' / tok off';

  return (
    <>
      <Header
        title="agy-dart Runtime Health"
        badges={[
          { text: isHealthy ? 'Healthy' : String(doc.status || 'Check Failed'), cls: isHealthy ? 'ok' : 'err' },
          ...(runtimeLabel ? [{ text: runtimeLabel, cls: 'mono' as const }] : []),
        ]}
        refreshable
        canRefresh={canRefresh}
        isRefreshing={isRefreshing}
        onRefresh={onRefresh}
      />

      <div class="grid">
        {cards.map((c) => (
          <div key={c.label} class="kpi">
            <div class="kpi-label">{c.label}</div>
            <div class="kpi-val">{c.val}</div>
            <div class="kpi-sub">{c.sub}</div>
          </div>
        ))}
      </div>

      <div class="panel">
        <div class="sec-title">Active Protections</div>
        <div class="pills">
          {toggles.map(([label, on]) => {
            const text = label.includes(':') ? label : `${label}: ${on ? 'on' : 'off'}`;
            return (
              <span key={label} class={on ? 'badge ok' : 'badge'}>
                {text}
              </span>
            );
          })}
        </div>
        {rd.enabled ? (
          <div class="kpi-sub">
            {`Read Dedup window: min ${fmtBytes(rd.minBytes || 0)}, max ${rd.maxSteps || 0} steps / ${rd.maxTurns || 0} turns${tokPart}`}
          </div>
        ) : null}
      </div>

      {showSmCallout ? <div class={`callout ${smSevCls}`}>{smPrimaryMsg + smActionHint}</div> : null}

      <div class="panel">
        <div class="sec-title">Config &amp; Project Filters</div>
        <div class="kpi-sub">{cfgLine}</div>
        <div class="kpi-sub">{pfLine}</div>
        {showGf ? <div class="kpi-sub">{gfLine}</div> : null}
      </div>
    </>
  );
}

export interface DiagnosticsAppProps {
  win?: Window;
  doc?: Document;
}

export function App({ win, doc }: DiagnosticsAppProps) {
  const [snap, setSnap] = useState<McpAppClientSnapshot>({
    view: { kind: 'connecting' },
    hostCapabilities: {},
    isRefreshing: false,
    tornDown: false,
  });
  const controllerRef = useRef<McpAppClientController | null>(null);

  useEffect(() => {
    const ctrl = createMcpAppClient({
      win,
      doc,
      onStateChange: (next) => setSnap(next),
    });
    controllerRef.current = ctrl;
    return () => {
      ctrl.teardown();
      controllerRef.current = null;
    };
  }, [win, doc]);

  const handleRefresh = () => {
    void controllerRef.current?.refresh();
  };

  const canRefresh = (cap: HostCapabilities, tool: string): boolean =>
    Boolean(cap.serverTools && tool);

  const { view, hostCapabilities, isRefreshing } = snap;

  if (view.kind === 'connecting') {
    return <div class="empty">Connecting to agy-dart diagnostics…</div>;
  }
  if (view.kind === 'loading') {
    return <div class="empty">Loading agy-dart diagnostics…</div>;
  }
  if (view.kind === 'cancelled') {
    return <div class="callout">Diagnostic request cancelled.</div>;
  }
  if (view.kind === 'error') {
    return (
      <>
        <Header
          title="agy-dart Diagnostics"
          badges={[{ text: 'Error', cls: 'err' }]}
          refreshable
          canRefresh={canRefresh(hostCapabilities, view.activeTool)}
          isRefreshing={isRefreshing}
          onRefresh={handleRefresh}
        />
        <div class="callout err">{view.message}</div>
      </>
    );
  }

  const { payload, activeTool } = view;
  const refreshable = canRefresh(hostCapabilities, activeTool);

  if (payload.kind === 'ctx_doctor' || payload.doctor) {
    return (
      <DoctorView
        data={payload}
        canRefresh={refreshable}
        isRefreshing={isRefreshing}
        onRefresh={handleRefresh}
      />
    );
  }
  if (payload.kind === 'ctx_stats' || payload.stats) {
    return (
      <StatsView
        data={payload}
        canRefresh={refreshable}
        isRefreshing={isRefreshing}
        onRefresh={handleRefresh}
      />
    );
  }

  return (
    <>
      <Header
        title="agy-dart Diagnostics"
        badges={[]}
        refreshable={false}
        canRefresh={false}
        isRefreshing={false}
        onRefresh={handleRefresh}
      />
      <pre class="mono">{JSON.stringify(payload, null, 2)}</pre>
    </>
  );
}
