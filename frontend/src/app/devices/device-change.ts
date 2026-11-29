import { DestroyRef, Injectable, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { MatDialog } from '@angular/material/dialog';
import {
  EMPTY,
  Observable,
  Subject,
  catchError,
  filter,
  finalize,
  ignoreElements,
  of,
  switchMap,
  takeUntil,
  tap,
} from 'rxjs';

import { I18n } from '../i18n/i18n';
import { DeviceService, problemMessage } from './devices';
import { PasswordDialog, PasswordDialogData, PasswordDialogResult } from './password-dialog';

/**
 * Makes a change to the hub with the password, for the dialog that provides it: asks for the
 * password in a dialog of its own, makes the change and reads the list of devices again. Each
 * dialog has its own, so one that is busy leaves the others' buttons alone.
 */
@Injectable()
export class DeviceChange {
  private readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly dialog = inject(MatDialog);
  private readonly destroyRef = inject(DestroyRef);

  /** Why the last change was refused; empty while none was. */
  readonly problem = signal('');
  readonly busy = signal(false);
  /** Emits when a change starts, to stop a failed change's reading of the list. */
  private readonly changeStarted = new Subject<void>();

  /**
   * Asks for the password, makes the change and reads the list again, then calls listRead. Emits
   * once when the change worked; a refused change shows its problem instead, and the list is read
   * again too, as a change that got no answer may still have been made. The buttons work again
   * right away rather than after that read, which can take as long again when the hub is gone; a
   * change started meanwhile stops that read, so it neither frees the buttons too early nor
   * overwrites the list the new change reads. A change still goes on once the dialog is closed,
   * but its read of the list stops: the device picker reads the list again in a few seconds.
   */
  run(
    ask: Omit<PasswordDialogData, 'passwordSet'>,
    makeChange: (result: PasswordDialogResult) => Observable<unknown>,
    listRead: () => void = () => undefined,
  ): Observable<unknown> {
    const data: PasswordDialogData = { ...ask, passwordSet: this.devices.passwordSet() };
    return this.dialog
      .open<PasswordDialog, PasswordDialogData, PasswordDialogResult>(PasswordDialog, { data })
      .afterClosed()
      .pipe(
        filter((result) => result !== undefined),
        tap(() => {
          this.changeStarted.next();
          this.busy.set(true);
          this.problem.set('');
        }),
        // Once the change worked, a list that cannot be read is no failure of
        // the change: the device picker reads the list again in a few seconds.
        switchMap((result) =>
          makeChange(result).pipe(
            switchMap(() =>
              this.devices.load().pipe(
                takeUntilDestroyed(this.destroyRef),
                catchError(() => of(null)),
                tap(() => listRead()),
              ),
            ),
          ),
        ),
        catchError((error: unknown) => {
          this.problem.set(problemMessage(error, this.i18n));
          this.busy.set(false);
          return this.devices.load().pipe(
            takeUntil(this.changeStarted),
            takeUntilDestroyed(this.destroyRef),
            ignoreElements(),
            catchError(() => EMPTY),
          );
        }),
        finalize(() => this.busy.set(false)),
      );
  }
}
