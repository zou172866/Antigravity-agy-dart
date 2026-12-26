import type { JSX } from 'preact';
import { t } from '../../shared/i18n';
import { formatBytes } from '../format';
import { GH_STAR_CLI_CMD, type DashboardState, type DashboardStore } from '../store';

interface StarBannerProps {
  state: DashboardState;
  store: DashboardStore;
}

interface OptionalStarPrompt {
  shouldShow?: boolean;
  state?: string;
  lifetimeSavedBytes?: number;
  milestoneSavedBytes?: number;
}

export function StarBanner({ state, store }: StarBannerProps): JSX.Element | null {
  const { locale } = state;
  const statsExtra = state.stats as (typeof state.stats & { starPrompt?: OptionalStarPrompt }) | null;
  const sp = statsExtra?.starPrompt;
  const shouldShow = Boolean(
    sp && sp.shouldShow && sp.state === 'pending' && !state.starBannerDismissed
  );

  if (!shouldShow) {
    return null;
  }

  const savedBytes = Number(sp?.lifetimeSavedBytes ?? sp?.milestoneSavedBytes ?? 0);
  const msg =
    savedBytes > 0
      ? t(locale, 'starBannerMsgSavings', { savedText: formatBytes(savedBytes) })
      : t(locale, 'starBannerMsgAudit');

  return (
    <section
      id="star-milestone-banner"
      class="star-banner"
      role="region"
      aria-label={t(locale, 'starBannerRegionLabel')}
      data-popout-hide="true"
    >
      <div id="star-banner-msg" class="star-banner-msg">
        {msg}
      </div>
      <div id="star-banner-actions" class="star-banner-actions">
        <a
          id="star-banner-open-btn"
          href="https://github.com/zou172866/Antigravity-agy-dart"
          target="_blank"
          rel="noopener noreferrer"
          class="btn btn-primary btn-sm"
          onClick={() => void store.handleStarBannerAction('clicked')}
        >
          {t(locale, 'starBannerOpenBtn')}
        </a>
        <button
          id="star-banner-dismiss-btn"
          type="button"
          class="btn btn-ghost btn-sm"
          onClick={() => void store.handleStarBannerAction('dismissed')}
        >
          {t(locale, 'starBannerDismissBtn')}
        </button>
        <button
          id="star-banner-copy-cli-btn"
          type="button"
          class="star-cli-link"
          title={t(locale, 'starBannerCopyCliTip')}
          onClick={() => void store.handleStarBannerAction('copied_cli')}
        >
          {t(locale, 'starBannerCopyCliBtn')}
        </button>
        {state.starCopyStatus && (
          <span id="star-banner-feedback" class="star-banner-feedback">
            {state.starCopyStatus === 'copied'
              ? t(locale, 'starBannerCopiedNotice')
              : t(locale, 'starBannerCopyFailedNotice', { cmd: GH_STAR_CLI_CMD })}
          </span>
        )}
      </div>
    </section>
  );
}
