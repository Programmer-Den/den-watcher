import { HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { Injectable, inject, signal } from '@angular/core';
import { tap } from 'rxjs';

/** Whether the hub refused to show where the phones and laptops were to this browser. */
@Injectable({ providedIn: 'root' })
export class LocationAccess {
  /** Set once a request for locations was refused, as they are locked and no password was given. */
  readonly locked = signal(false);
}

/** Notes in LocationAccess when the hub answers that the locations are locked (401 locationLocked). */
export const locationLockInterceptor: HttpInterceptorFn = (request, next) => {
  const access = inject(LocationAccess);
  return next(request).pipe(
    tap({
      error: (error: unknown) => {
        if (
          error instanceof HttpErrorResponse &&
          error.status === 401 &&
          (error.error as { problem?: string } | null)?.problem === 'locationLocked'
        ) {
          access.locked.set(true);
        }
      },
    }),
  );
};
