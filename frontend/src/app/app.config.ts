import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { ApplicationConfig, provideBrowserGlobalErrorListeners } from '@angular/core';

import { hubConnectionInterceptor } from './connection/connection';
import { locationLockInterceptor } from './location/location-access';

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    provideHttpClient(withInterceptors([hubConnectionInterceptor, locationLockInterceptor])),
  ],
};
