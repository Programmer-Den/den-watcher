import { DOCUMENT, Injectable, effect, inject } from '@angular/core';

import { DeviceService } from '../devices/devices';

const WIFI = '#/wifi';
const DEVICE = '#/device/';

/**
 * Keeps the address in step with what the page shows, so each device has a link of its own and the
 * browser's Back works. What is shown is DeviceService's, as dialogs such as the alert log's change
 * it there too. Any other address, such as the old page's comparison, is the overview.
 */
@Injectable({ providedIn: 'root' })
export class Address {
  private readonly devices = inject(DeviceService);
  private readonly window = inject(DOCUMENT).defaultView;
  private readonly location = inject(DOCUMENT).location;

  /** The page's address without the part that tells what it shows. */
  readonly overview = this.location.pathname + this.location.search + '#';

  constructor() {
    this.read();
    // The page lives as long as this service, so the listener is never taken off.
    this.window?.addEventListener('hashchange', () => {
      this.read();
      this.window?.scrollTo(0, 0);
    });
    effect(() => {
      const shown = this.shown();
      // The address still names a removed device after DeviceService went back to the hub.
      if (this.gone(this.location.hash) || this.gone(shown)) {
        this.devices.goHome();
        this.correct();
      } else if (this.location.hash !== shown) {
        this.location.hash = shown;
      }
    });
  }

  /** The link to a device's page. */
  device(id: string): string {
    return this.overview.slice(0, -1) + DEVICE + encodeURIComponent(id);
  }

  /** The link to the Wi-Fi map. */
  wifi(): string {
    return this.overview.slice(0, -1) + WIFI;
  }

  private shown(): string {
    if (this.devices.wifiMap()) {
      return WIFI;
    }
    return this.devices.home() || this.devices.comparing()
      ? ''
      : DEVICE + encodeURIComponent(this.devices.selectedId());
  }

  private read(): void {
    const hash = this.location.hash;
    if (hash === WIFI) {
      this.devices.showWifiMap();
    } else if (hash.startsWith(DEVICE)) {
      this.devices.show(decoded(hash.slice(DEVICE.length)));
    } else {
      this.devices.goHome();
    }
    this.correct();
  }

  /** Whether an address is that of a device that is not in the list, once it was read. */
  private gone(hash: string): boolean {
    return (
      this.devices.loaded() &&
      hash.startsWith(DEVICE) &&
      !this.devices.devices().some((d) => d.id === decoded(hash.slice(DEVICE.length)))
    );
  }

  /** Puts right an address that is not what is shown, without a step for the browser's Back. */
  private correct(): void {
    const shown = this.shown();
    if (this.location.hash !== shown) {
      this.window?.history.replaceState(null, '', this.overview.slice(0, -1) + shown);
    }
  }
}

/** A part of an address decoded, or as it is where it was not encoded right. */
function decoded(part: string): string {
  try {
    return decodeURIComponent(part);
  } catch {
    return part;
  }
}
