import type { useI18n } from '../../platform/i18n/I18nProvider';
import type { Approval } from './types';

/** The backend labels a ring approval "<reference> ring <n>"; the word is shown in the reader's language. */
export const subjectTitle = (approval: Approval, t: ReturnType<typeof useI18n>['t']) =>
  approval.subjectType === 'deployment_ring'
    ? approval.subjectLabel.replace(/ ring (\d+)$/, (_, position: string) =>
        t('approvals.ringSuffix', { position }),
      )
    : approval.subjectLabel;
