import { useAsync } from '../../platform/api/useAsync';
import { useI18n } from '../../platform/i18n/I18nProvider';
import { Link } from '../../platform/router/Router';
import { ApiErrorAlert } from '../../platform/ui/ApiErrorAlert';
import { changesApi } from '../changes/api';
import { planningApi } from '../planning/api';
import { remoteAccessApi } from '../remoteaccess/api';

const subjects = {
  change: {
    load: changesApi.get,
    path: '/changes',
    open: 'approvals.openChange',
    noAccess: 'approvals.changeNoAccess',
  },
  initiative: {
    load: planningApi.get,
    path: '/initiatives',
    open: 'approvals.openInitiative',
    noAccess: 'approvals.initiativeNoAccess',
  },
  remote_access_session: {
    load: remoteAccessApi.session,
    path: '/remote-access/sessions',
    open: 'approvals.openRemoteSession',
    noAccess: 'approvals.remoteSessionNoAccess',
  },
} as const;

export type LinkedSubjectType = keyof typeof subjects;

export const isLinkedSubjectType = (type: string): type is LinkedSubjectType =>
  Object.hasOwn(subjects, type);

/**
 * Link to the subject of an approval. Whether the caller may read it is asked of the backend, which
 * also lets approvers in (an Initiative only while it is proposed), so permissions cannot tell.
 * `version` asks again after a decision.
 */
export function SubjectLink({
  type,
  id,
  version,
}: {
  type: LinkedSubjectType;
  id: string;
  version: number;
}) {
  const { t } = useI18n();
  const subject = subjects[type];
  const probe = useAsync<unknown>((signal) => subject.load(id, signal), [type, id, version]);
  if (probe.loading) return null;
  if (probe.error) {
    if (probe.error.status === 403 || probe.error.status === 404) {
      return <p>{t(subject.noAccess)}</p>;
    }
    return <ApiErrorAlert error={probe.error} onRetry={probe.reload} />;
  }
  return (
    <p>
      <Link to={`${subject.path}/${encodeURIComponent(id)}`}>{t(subject.open)}</Link>
    </p>
  );
}
