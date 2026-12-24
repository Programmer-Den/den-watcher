import { Type } from '@angular/core';

import { App } from '../app';

/** The page at an address: the new one at /v2, loaded only there, and the old one everywhere else. */
export async function rootOf(location: Location): Promise<Type<unknown>> {
  return /\/v2(\.html)?\/?$/i.test(location.pathname) ? (await import('./v2')).V2 : App;
}
