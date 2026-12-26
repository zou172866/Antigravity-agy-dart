import type {
  CacheDiagResponse,
  CheckStatus,
  ResumeResponse,
  SearchScope,
  SessionCheckpoint,
  TranscriptCheckRecord,
  UnresolvedFailure,
  VerificationSlot,
} from '../generated/api-contract';
import { t, type Locale } from '../shared/i18n';
import type { DashboardState } from './store';

export type GuidanceOutcome = 'pass' | 'fail' | 'timeout';

export type GuidanceKind = 'critical' | 'fresh_window' | 'purify' | 'timeout' | 'fail' | 'pass' | 'none';

export type GuidanceTone = 'is-danger' | 'is-warn' | 'is-ok' | 'is-neutral';

export interface GuidanceCheckItem {
  outcome: GuidanceOutcome;
  kind: string;
  checkKey: string;
  name: string;
  command: string;
  batchNames?: string[];
  exitCode: number | null;
  firstErrorLine: string;
  errorExcerpt: string;
  missingDetails: boolean;
  missingFailureCount: number;
  summaryHeader: string;
  files: string[];
  at: string | null;
}

export interface NormalizedCheckStatus {
  latestCheck: GuidanceCheckItem | null;
  latestRealFailure: GuidanceCheckItem | null;
  unresolvedFailures: GuidanceCheckItem[];
  hasConfirmedResult: boolean;
}

export interface GuidanceLoopWatch {
  editFailOscillations?: number;
  oscillatingFiles?: string[];
}

export type GuidanceFailureInput = Partial<UnresolvedFailure> & {
  firstErrorLine?: string;
  missingFailureCount?: number;
};

export type GuidanceSlotInput = Omit<
  Partial<VerificationSlot>,
  'unresolvedFailures' | 'previousFailure'
> & {
  firstErrorLine?: string;
  missingFailureCount?: number;
  batchNames?: string[];
  unresolvedFailures?: GuidanceFailureInput[];
  previousFailure?: GuidanceFailureInput | null;
};

export type GuidanceCheckpointInput = Omit<Partial<SessionCheckpoint>, 'lastTest' | 'lastBuild'> & {
  lastTest?: GuidanceSlotInput | null;
  lastBuild?: GuidanceSlotInput | null;
};

export type GuidanceResumeInput = Omit<Partial<ResumeResponse>, 'sessionCheckpoint'> & {
  sessionCheckpoint?: GuidanceCheckpointInput | null;
};

export type GuidanceCheckRecordInput = Partial<TranscriptCheckRecord> & {
  batchNames?: string[];
};

export type GuidanceCheckStatusInput = Omit<
  Partial<CheckStatus>,
  'latestCheck' | 'latestRealFailure' | 'unresolvedFailures'
> & {
  latestCheck?: GuidanceCheckRecordInput | null;
  latestRealFailure?: GuidanceCheckRecordInput | null;
  unresolvedFailures?: Array<GuidanceCheckRecordInput | null | undefined>;
};

export type GuidanceCacheDiagInput = Omit<Partial<CacheDiagResponse>, 'checkStatus'> & {
  checkStatus?: GuidanceCheckStatusInput | null;
  loopWatch?: GuidanceLoopWatch | null;
  compactAdvice?: string | null;
};

export interface PanelGuidanceState {
  kind: GuidanceKind;
  tone: GuidanceTone;
  text: string;
  showHandoffBtn: boolean;
  errorDetail: GuidanceCheckItem | null;
  errorIsPrevious: boolean;
}

export interface ResolvePanelGuidanceOptions {
  kv?: GuidanceCacheDiagInput | null;
  resume?: GuidanceResumeInput | null;
  scope?: SearchScope;
  isConfirmed?: boolean;
  locale: Locale;
}

interface TimestampedCheckItem extends GuidanceCheckItem {
  _ts: number;
}

const GENERIC_CHECK_NAME_RE = /^(?:check|checks|verify|run_checks)$/i;
const DURATION_SUFFIX_RE = /\s+\(\d+(?:\.\d+)?\s*(?:ms|s)\)$/i;
const LEGACY_TIMEOUT_SUMMARY_RE = /(?:Verify \[TIMEOUT\b|\(timed out\)|## \[TIMEOUT\b)/i;
const LEGACY_TIMEOUT_EXCERPT_RE = /^\s*(?:TIMED OUT|Command timed out\b)/i;
const REAL_FAILURE_MARKER_RE = /\b(?:AssertionError|TypeError|ReferenceError|SyntaxError|error\s+TS\d+|FAIL\b)/i;
const SUMMARY_FAIL_COUNT_RE = /^Checks:\s*\d+\/\d+\s+passed,\s*(\d+)\s+failed/i;

function isSpecificSessionId(id: string | undefined | null): id is string {
  return Boolean(id && id !== 'default' && id !== 'all' && id !== 'app');
}

function normalizeExitCode(raw: unknown): number | null {
  return typeof raw === 'number' && Number.isFinite(raw) ? raw : null;
}

function parseTimestampMs(raw: string | null | undefined): number {
  if (!raw) return 0;
  const ms = Date.parse(raw);
  return Number.isFinite(ms) ? ms : 0;
}

export function isConfirmedConversation(
  state: Pick<
    DashboardState,
    'scope' | 'autoFollow' | 'lockedConversationId' | 'island' | 'stats' | 'cacheDiag' | 'resume'
  >
): boolean {
  if (state.scope !== 'conversation') return false;
  if (!state.autoFollow && isSpecificSessionId(state.lockedConversationId)) return true;
  return (
    isSpecificSessionId(state.island?.activeConversationId) ||
    isSpecificSessionId(state.stats?.sessionId) ||
    isSpecificSessionId(state.cacheDiag?.sessionId) ||
    isSpecificSessionId(state.resume?.sessionId)
  );
}

export function stripCheckDurationSuffix(raw: string | null | undefined): string {
  const collapsed = String(raw ?? '').replace(/\s+/g, ' ').trim();
  if (!collapsed) return '';
  return collapsed.replace(DURATION_SUFFIX_RE, '').trim();
}

export function formatPassedCheckDisplayName(
  rec: Pick<GuidanceCheckItem, 'batchNames' | 'name' | 'command'> | null | undefined,
  locale: Locale
): string {
  if (!rec) return '';
  if (Array.isArray(rec.batchNames) && rec.batchNames.length > 1) {
    const cleanBatch = rec.batchNames
      .map((name) => stripCheckDurationSuffix(name))
      .filter((name) => name && !GENERIC_CHECK_NAME_RE.test(name));
    if (cleanBatch.length > 0) {
      const sep = locale === 'zh' ? '、' : ', ';
      const shown = cleanBatch.slice(0, 3).join(sep);
      const label = cleanBatch.length > 3 ? `${shown} +${cleanBatch.length - 3}` : shown;
      return label.length > 64 ? `${label.slice(0, 61)}...` : label;
    }
  }
  const raw = stripCheckDurationSuffix(rec.name || rec.command || '');
  if (!raw || GENERIC_CHECK_NAME_RE.test(raw)) return '';
  return raw.length > 64 ? `${raw.slice(0, 61)}...` : raw;
}

function normalizeCheckRecord(rec: GuidanceCheckRecordInput): GuidanceCheckItem {
  const outcome: GuidanceOutcome =
    rec.outcome === 'pass' || rec.outcome === 'timeout' ? rec.outcome : 'fail';
  const missingDetails = Boolean(rec.missingDetails);
  const files = Array.isArray(rec.files) ? rec.files.filter((f): f is string => Boolean(f)) : [];
  const batchNames = Array.isArray(rec.batchNames) && rec.batchNames.length > 0
    ? rec.batchNames.slice(0, 4)
    : undefined;
  return {
    outcome,
    kind: rec.kind || 'test',
    checkKey: rec.checkKey || '',
    name: rec.name || rec.command || (rec.kind === 'build' ? 'build' : 'test'),
    command: rec.command || '',
    ...(batchNames ? { batchNames } : {}),
    exitCode: normalizeExitCode(rec.exitCode),
    firstErrorLine: rec.firstErrorLine || '',
    errorExcerpt: rec.errorExcerpt || '',
    missingDetails,
    missingFailureCount: missingDetails ? Math.max(1, Number(rec.missingFailureCount || 1)) : 0,
    summaryHeader: rec.summaryHeader || '',
    files,
    at: rec.at || null,
  };
}

function toTimestampedFailure(fallbackKind: string, pf: GuidanceFailureInput): TimestampedCheckItem {
  const pfKind = pf.kind || fallbackKind || 'test';
  const pfSummary = String(pf.summary ?? '');
  const pfExcerpt = String(pf.failureExcerpt ?? '');
  const pfMissing = Boolean(pf.missingDetails);
  const command = pf.command || '';
  const name =
    pfMissing && !command
      ? pfSummary || 'run_checks'
      : stripCheckDurationSuffix(pf.name || '') || command || (pfKind === 'build' ? 'build' : 'test');
  return {
    outcome: 'fail',
    kind: pfKind,
    checkKey: pf.checkKey || '',
    name,
    command,
    exitCode: pfMissing ? null : normalizeExitCode(pf.exitCode),
    firstErrorLine: pf.firstErrorLine || '',
    errorExcerpt: pfExcerpt || (pfMissing ? '' : pfSummary),
    missingDetails: pfMissing,
    missingFailureCount: pfMissing ? Math.max(1, Number(pf.missingFailureCount || 1)) : 0,
    summaryHeader: pfSummary,
    files: [],
    at: pf.at || null,
    _ts: parseTimestampMs(pf.at),
  };
}

export function buildCheckpointCheckFallback(
  resumeData: GuidanceResumeInput | null | undefined
): NormalizedCheckStatus | null {
  const cp = resumeData?.sessionCheckpoint;
  if (!cp) return null;

  const items: TimestampedCheckItem[] = [];
  const preservedFailures: TimestampedCheckItem[] = [];

  const pushSlot = (kind: 'test' | 'build', slot: GuidanceSlotInput | null | undefined): void => {
    if (!slot) return;
    const summaryStr = String(slot.summary ?? '');
    const excerptStr = String(slot.failureExcerpt ?? '');
    const hasExplicitTimeout = slot.outcome === 'timeout' || slot.timedOut === true;
    const hasLegacyTimeout =
      !slot.ok &&
      !slot.outcome &&
      (LEGACY_TIMEOUT_SUMMARY_RE.test(summaryStr) ||
        (LEGACY_TIMEOUT_EXCERPT_RE.test(excerptStr) && !REAL_FAILURE_MARKER_RE.test(excerptStr)));
    const isTimeout = hasExplicitTimeout || hasLegacyTimeout;
    const outcome: GuidanceOutcome = slot.ok ? 'pass' : isTimeout ? 'timeout' : 'fail';

    let missingDetails = Boolean(slot.missingDetails);
    let missingFailureCount = Math.max(0, Number(slot.missingFailureCount || 0));
    if (outcome === 'fail' && !excerptStr && !missingDetails) {
      const sumFailMatch = summaryStr.match(SUMMARY_FAIL_COUNT_RE);
      const count = sumFailMatch?.[1] ? Number(sumFailMatch[1]) : 0;
      if (count > 0) {
        missingDetails = true;
        missingFailureCount = count;
      }
    }

    const command = slot.command || '';
    const batchNames = Array.isArray(slot.batchNames) && slot.batchNames.length > 0
      ? slot.batchNames.slice(0, 4)
      : undefined;
    // Preserve unknown exit codes as null rather than coercing to 1.
    const exitCode =
      outcome === 'timeout'
        ? slot.exitCode === 124
          ? 124
          : null
        : (normalizeExitCode(slot.exitCode) ?? (slot.ok ? 0 : null));

    items.push({
      outcome,
      kind,
      checkKey: slot.checkKey || '',
      name: missingDetails && !command ? summaryStr || 'run_checks' : command || kind,
      command,
      ...(batchNames ? { batchNames } : {}),
      exitCode,
      firstErrorLine: outcome === 'fail' ? slot.firstErrorLine || '' : '',
      errorExcerpt: outcome === 'fail' ? excerptStr || (missingDetails ? '' : summaryStr) : '',
      missingDetails: outcome === 'fail' ? missingDetails : false,
      missingFailureCount: outcome === 'fail' && missingDetails ? Math.max(1, missingFailureCount || 1) : 0,
      summaryHeader: summaryStr,
      files: [],
      at: slot.at || null,
      _ts: parseTimestampMs(slot.at),
    });

    if (Array.isArray(slot.unresolvedFailures) && slot.unresolvedFailures.length > 0) {
      for (const pf of slot.unresolvedFailures) {
        if (pf) preservedFailures.push(toTimestampedFailure(kind, pf));
      }
    } else if (outcome === 'timeout' && slot.previousFailure) {
      preservedFailures.push(toTimestampedFailure(kind, slot.previousFailure));
    }
  };

  pushSlot('test', cp.lastTest);
  pushSlot('build', cp.lastBuild);
  if (items.length === 0) return null;

  items.sort((a, b) => b._ts - a._ts);
  const rawFailures = [...preservedFailures, ...items.filter((item) => item.outcome === 'fail')].sort(
    (a, b) => b._ts - a._ts
  );
  const seenFailKeys = new Set<string>();
  const unresolvedFailures: GuidanceCheckItem[] = [];
  for (const f of rawFailures) {
    const dedup = f.checkKey || `${f.kind}:${f.command || f.name}:${f.missingDetails ? 'm' : 'r'}`;
    if (seenFailKeys.has(dedup)) continue;
    seenFailKeys.add(dedup);
    unresolvedFailures.push(stripInternalTs(f));
  }

  return {
    latestCheck: stripInternalTs(items[0]!),
    latestRealFailure: unresolvedFailures[0] ?? null,
    unresolvedFailures,
    hasConfirmedResult: true,
  };
}

function stripInternalTs(item: TimestampedCheckItem): GuidanceCheckItem {
  const { _ts: _, ...rest } = item;
  return rest;
}

function backfillMissingErrorExcerpt(
  latestRealFailure: GuidanceCheckItem,
  cpFallback: NormalizedCheckStatus
): GuidanceCheckItem {
  if (
    !latestRealFailure.checkKey ||
    !latestRealFailure.command ||
    latestRealFailure.missingDetails ||
    latestRealFailure.errorExcerpt ||
    latestRealFailure.firstErrorLine
  ) {
    return latestRealFailure;
  }

  const match = cpFallback.unresolvedFailures.find(
    (f) =>
      !f.missingDetails &&
      f.checkKey === latestRealFailure.checkKey &&
      f.command === latestRealFailure.command &&
      f.exitCode === latestRealFailure.exitCode &&
      (!f.at || !latestRealFailure.at || Date.parse(f.at) >= Date.parse(latestRealFailure.at))
  );

  if (!match?.errorExcerpt) {
    return latestRealFailure;
  }
  return {
    ...latestRealFailure,
    errorExcerpt: match.errorExcerpt,
    firstErrorLine: match.firstErrorLine,
  };
}

export function resolvePanelGuidanceState(opts: ResolvePanelGuidanceOptions): PanelGuidanceState {
  const { kv = null, resume = null, locale } = opts;
  const scope = opts.scope ?? 'conversation';
  const hasTx = Boolean(kv && kv.transcriptFound && kv.turnsWithUsage);
  const isConvScope = scope === 'conversation';
  const isConfirmed = Boolean(opts.isConfirmed);

  let checkStatus: NormalizedCheckStatus | null =
    isConvScope && kv?.checkStatus
      ? {
          latestCheck: kv.checkStatus.latestCheck ? normalizeCheckRecord(kv.checkStatus.latestCheck) : null,
          latestRealFailure: kv.checkStatus.latestRealFailure
            ? normalizeCheckRecord(kv.checkStatus.latestRealFailure)
            : null,
          unresolvedFailures: Array.isArray(kv.checkStatus.unresolvedFailures)
            ? kv.checkStatus.unresolvedFailures
                .filter((f): f is GuidanceCheckRecordInput => Boolean(f))
                .map(normalizeCheckRecord)
            : [],
          hasConfirmedResult: Boolean(kv.checkStatus.hasConfirmedResult),
        }
      : null;

  const cpFallback = isConvScope && isConfirmed ? buildCheckpointCheckFallback(resume) : null;
  if ((!checkStatus || !checkStatus.hasConfirmedResult) && cpFallback) {
    checkStatus = cpFallback;
  }

  const latestCheck = checkStatus?.latestCheck ?? null;
  let unresolvedFailures = checkStatus?.unresolvedFailures ?? [];

  // A tail-sampled transcript confirms only the latest outcome, not whether earlier checkpoint failures cleared.
  if (
    kv?.transcriptSampling?.isTailSampled &&
    cpFallback &&
    unresolvedFailures.length === 0 &&
    !checkStatus?.latestRealFailure &&
    latestCheck?.outcome !== 'fail'
  ) {
    unresolvedFailures = cpFallback.unresolvedFailures;
  }

  let latestRealFailure = checkStatus?.latestRealFailure ?? unresolvedFailures[0] ?? null;

  if (cpFallback && checkStatus !== cpFallback && latestRealFailure) {
    latestRealFailure = backfillMissingErrorExcerpt(latestRealFailure, cpFallback);
  }

  const lw = kv?.loopWatch ?? null;
  const oscCount = Number(lw?.editFailOscillations ?? 0);
  const oscFile =
    (Array.isArray(lw?.oscillatingFiles) && lw.oscillatingFiles[0]) ||
    (Array.isArray(latestRealFailure?.files) && latestRealFailure.files[0]) ||
    '';
  const isCritical = Boolean(hasTx && kv?.watermark === 'critical');

  // Priority 1: Context critical watermark always wins.
  if (isCritical) {
    const failDetail = latestRealFailure ?? (latestCheck?.outcome === 'fail' ? latestCheck : null);
    const isFresh = kv?.compactAdvice === 'handoff_fresh_window';
    return {
      kind: isFresh ? 'fresh_window' : 'critical',
      tone: 'is-danger',
      text: t(locale, isFresh ? 'guidanceFreshWindow' : 'guidanceCritical'),
      showHandoffBtn: true,
      errorDetail: failDetail,
      errorIsPrevious: Boolean(failDetail && latestCheck?.outcome === 'timeout'),
    };
  }

  // Priority 2: Latest check timed out (preserve any earlier real failure as previous).
  if (latestCheck?.outcome === 'timeout') {
    return {
      kind: 'timeout',
      tone: 'is-warn',
      text: t(locale, 'guidanceTimeout'),
      showHandoffBtn: false,
      errorDetail: latestRealFailure,
      errorIsPrevious: true,
    };
  }

  // Priority 3: Any active oscillation, latest failure, or unresolved earlier failure.
  const hasRealFailure =
    oscCount >= 2 || latestCheck?.outcome === 'fail' || unresolvedFailures.length > 0;
  if (hasRealFailure) {
    const failDetail: GuidanceCheckItem =
      latestRealFailure ??
      (latestCheck?.outcome === 'fail' ? latestCheck : null) ?? {
        outcome: 'fail',
        kind: 'test',
        checkKey: '',
        name: oscFile || 'check',
        command: '',
        exitCode: null,
        firstErrorLine: '',
        errorExcerpt: '',
        missingDetails: false,
        missingFailureCount: 0,
        summaryHeader: '',
        files: oscFile ? [oscFile] : [],
        at: null,
      };
    const isMissingDetailsFailure = Boolean(
      failDetail.missingDetails && !failDetail.errorExcerpt && !failDetail.firstErrorLine
    );
    let text: string;
    if (isMissingDetailsFailure) {
      const missCount = Math.max(1, failDetail.missingFailureCount || unresolvedFailures.length || 1);
      if (latestCheck?.outcome === 'pass') {
        text = t(locale, 'guidanceFailPrevBatchMissingDetails');
      } else {
        text =
          missCount === 1
            ? t(locale, 'guidanceFailMissingDetailsOne')
            : t(locale, 'guidanceFailMissingDetailsMany', { n: missCount });
      }
    } else if (oscCount >= 2) {
      if (oscCount === 2) {
        text = oscFile
          ? t(locale, 'guidanceFailTwoRoundsFile', { file: oscFile })
          : t(locale, 'guidanceFailTwoRounds');
      } else {
        text = oscFile
          ? t(locale, 'guidanceFailManyRoundsFile', { file: oscFile, n: oscCount })
          : t(locale, 'guidanceFailManyRounds', { n: oscCount });
      }
    } else {
      const checkName = stripCheckDurationSuffix(latestRealFailure?.name || latestCheck?.name || '');
      if (latestCheck?.outcome === 'pass' && checkName) {
        text = t(locale, 'guidanceFailUnresolvedCheck', { name: checkName });
      } else {
        text = checkName
          ? t(locale, 'guidanceFailSingleCheck', { name: checkName })
          : t(locale, 'guidanceFailSingle');
      }
    }
    return {
      kind: 'fail',
      tone: 'is-danger',
      text,
      showHandoffBtn: false,
      errorDetail: failDetail,
      errorIsPrevious: false,
    };
  }

  // Priority 3.5: Warn/ok fresh-window or high-reasoning purify guidance.
  if (hasTx && (kv?.watermark === 'warn' || kv?.watermark === 'ok')) {
    if (kv.compactAdvice === 'handoff_fresh_window') {
      return {
        kind: 'fresh_window',
        tone: 'is-danger',
        text: t(locale, 'guidanceFreshWindow'),
        showHandoffBtn: true,
        errorDetail: null,
        errorIsPrevious: false,
      };
    }
    if (kv.compactAdvice === 'high_reasoning_purify') {
      return {
        kind: 'purify',
        tone: 'is-warn',
        text: t(locale, 'guidancePurify'),
        showHandoffBtn: true,
        errorDetail: null,
        errorIsPrevious: false,
      };
    }
  }

  // Priority 4: Latest related check passed with no unresolved failures.
  if (latestCheck?.outcome === 'pass') {
    const passedName = formatPassedCheckDisplayName(latestCheck, locale);
    return {
      kind: 'pass',
      tone: 'is-ok',
      text: passedName ? t(locale, 'guidancePassNamed', { name: passedName }) : t(locale, 'guidancePass'),
      showHandoffBtn: false,
      errorDetail: null,
      errorIsPrevious: false,
    };
  }

  // Priority 5: No confirmed check result in current session.
  return {
    kind: 'none',
    tone: 'is-neutral',
    text: t(locale, 'guidanceNoCheck'),
    showHandoffBtn: false,
    errorDetail: null,
    errorIsPrevious: false,
  };
}
