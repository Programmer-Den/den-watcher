import { I18n } from '../i18n/i18n';
import { formatDuration } from '../metrics/format';
import { HealthProblem } from './devices';

/** Says in words what needs a look about a device, for the version of the hub. */
export function healthText(problem: HealthProblem, hubVersion: string, i18n: I18n): string {
  switch (problem.kind) {
    case 'pairing':
      return i18n.t(
        problem.detail === 'wrong'
          ? 'devicesDialog.healthPairingWrong'
          : 'devicesDialog.healthPairingNeeded',
      );
    case 'version':
      return i18n.t('devicesDialog.healthVersion', {
        version: problem.detail ?? '',
        hub: hubVersion,
      });
    case 'addOn':
      return i18n.t('devicesDialog.healthAddOn', { addOn: problem.detail ?? '' });
    case 'clock': {
      const seconds = problem.seconds ?? 0;
      return i18n.t(
        seconds < 0 ? 'devicesDialog.healthClockBehind' : 'devicesDialog.healthClockAhead',
        { time: formatDuration(Math.abs(seconds), i18n) },
      );
    }
  }
}
