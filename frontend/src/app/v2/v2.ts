import { DOCUMENT } from '@angular/common';
import { Component, computed, inject } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';

import { AlertNotifications } from '../alerts/alert-notifications';
import { AlertTab } from '../alerts/alert-tab';
import { AlertsButton } from '../alerts/alerts-button';
import { ConnectionBanner } from '../connection/connection-banner';
import { DeviceService, deviceName } from '../devices/devices';
import { ManageButton } from '../devices/manage-button';
import { I18n } from '../i18n/i18n';
import { InstallService } from '../install/install';
import { InstallButton } from '../install/install-button';
import { LanguageSwitcher } from '../language/language-switcher';
import { LocationAccess } from '../location/location-access';
import { LocationLocked } from '../location/location-locked';
import { Mascot } from '../mascot/mascot';
import { ThemeToggle } from '../theme/theme-toggle';
import { MissingPart, MissingParts } from '../update/missing-part';
import { UpdateNotice } from '../update/update-notice';
import { UpdatesLink } from '../update/updates-link';
import { VersionFooter } from '../update/version-footer';
import { WifiMap } from '../wifimap/wifi-map';
import { Address } from './address';
import { DevicePage } from './device-page';
import { Notes } from './notes';
import { Overview } from './overview';

/**
 * The new page of the hub, at /v2 beside the old one until it takes its place: an overview of every
 * device by room, and a page for each device. The old page's dialogs and maps are used here too.
 */
@Component({
  selector: 'app-root',
  imports: [
    AlertsButton,
    ConnectionBanner,
    DevicePage,
    InstallButton,
    LanguageSwitcher,
    LocationLocked,
    ManageButton,
    Mascot,
    MissingPart,
    Overview,
    ThemeToggle,
    UpdateNotice,
    UpdatesLink,
    VersionFooter,
    WifiMap,
  ],
  templateUrl: './v2.html',
  styleUrl: './v2.css',
})
export class V2 {
  protected readonly devices = inject(DeviceService);
  protected readonly address = inject(Address);
  protected readonly i18n = inject(I18n);
  protected readonly parts = inject(MissingParts);
  protected readonly locationAccess = inject(LocationAccess);
  /** The old page, which still has the comparison, the timeline and the wall display. */
  protected readonly oldPage = inject(DOCUMENT).baseURI;

  protected readonly several = computed(() => this.devices.devices().length > 1);
  /** What is shown; a device on its own has no overview. */
  protected readonly view = computed(() => {
    if (this.several() && this.devices.wifiMap()) {
      return 'wifi';
    }
    return this.several() && this.devices.home() ? 'overview' : 'device';
  });
  /** The entries of the list that jumps to a device. */
  protected readonly names = computed(() =>
    this.devices.devices().map((d) => ({ id: d.id, name: deviceName(d, this.i18n) })),
  );

  constructor() {
    this.devices.polling.pipe(takeUntilDestroyed()).subscribe();
    inject(Notes).watch.pipe(takeUntilDestroyed()).subscribe();
    // They tell about alerts in the tab's title and in the browser's notifications, and start the
    // service worker, as on the old page.
    inject(AlertTab);
    inject(AlertNotifications);
    inject(InstallService);
  }

  protected jump(event: Event): void {
    const id = (event.target as HTMLSelectElement).value;
    if (id) {
      this.devices.show(id);
    } else {
      this.devices.goHome();
    }
  }
}
