import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';
import { MatFormFieldModule } from '@angular/material/form-field';
import { MatInputModule } from '@angular/material/input';

import { I18n } from '../i18n/i18n';
import { DeviceChange } from './device-change';
import { DeviceService, QuietHours } from './devices';

/**
 * Sets the time of each day in which nobody is told about new alerts, or turns it off, with the
 * password.
 */
@Component({
  selector: 'app-quiet-hours-dialog',
  imports: [
    MatButtonModule,
    MatDialogActions,
    MatDialogClose,
    MatDialogContent,
    MatDialogTitle,
    MatFormFieldModule,
    MatInputModule,
  ],
  providers: [DeviceChange],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('quietHours.title') }}</h2>
    <mat-dialog-content>
      <p class="hint">{{ i18n.t('quietHours.hint') }}</p>
      @if (failed()) {
        <p class="error" role="alert">{{ i18n.t('quietHours.failed') }}</p>
      } @else if (quiet(); as quiet) {
        <form (submit)="$event.preventDefault(); save()">
          <mat-form-field>
            <mat-label>{{ i18n.t('quietHours.from') }}</mat-label>
            <input
              matInput
              type="time"
              name="from"
              [value]="from()"
              (input)="edit(from, $any($event.target).value)"
            />
          </mat-form-field>
          <mat-form-field>
            <mat-label>{{ i18n.t('quietHours.to') }}</mat-label>
            <input
              matInput
              type="time"
              name="to"
              [value]="to()"
              (input)="edit(to, $any($event.target).value)"
            />
          </mat-form-field>
          <p class="hint">
            {{
              from() !== '' && from() === to()
                ? i18n.t('quietHours.same')
                : i18n.t('quietHours.clock', { time: quiet.clock })
            }}
          </p>
          <div class="buttons">
            @if (quiet.from) {
              <button mat-button type="button" [disabled]="change.busy()" (click)="set('', '')">
                {{ i18n.t('quietHours.turnOff') }}
              </button>
            }
            <button mat-stroked-button type="submit" [disabled]="change.busy() || !canSave()">
              {{ i18n.t('quietHours.save') }}
            </button>
          </div>
        </form>
        @if (saved()) {
          <p class="hint" role="status">{{ i18n.t('quietHours.saved') }}</p>
        }
      } @else {
        <p class="hint">{{ i18n.t('dashboard.loading') }}</p>
      }
      @if (change.problem()) {
        <p class="error" role="alert">{{ change.problem() }}</p>
      }
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
  styles: `
    .buttons {
      display: flex;
      flex: 1 0 100%;
      justify-content: flex-end;
      gap: 0.5rem;
      margin: 0 0 0.75rem;
    }
  `,
})
export class QuietHoursDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  protected readonly change = inject(DeviceChange);

  /** What the hub told; null until it is read. */
  protected readonly quiet = signal<QuietHours | null>(null);
  protected readonly failed = signal(false);
  /** The times as picked, as HH:MM; empty while one is not complete. */
  protected readonly from = signal('');
  protected readonly to = signal('');
  /** Set once the hours were saved in this dialog. */
  protected readonly saved = signal(false);

  /** Whether the times picked are whole, not the same, and differ from the ones set. */
  protected readonly canSave = computed(() => {
    const [from, to, quiet] = [this.from(), this.to(), this.quiet()];
    return from !== '' && to !== '' && from !== to && (from !== quiet?.from || to !== quiet?.to);
  });

  constructor() {
    this.devices
      .quietHours()
      .pipe(takeUntilDestroyed())
      .subscribe({
        next: (quiet) => {
          this.quiet.set(quiet);
          this.from.set(quiet.from);
          this.to.set(quiet.to);
        },
        error: () => this.failed.set(true),
      });
  }

  protected edit(time: typeof this.from, value: string): void {
    time.set(value);
    this.saved.set(false);
  }

  protected save(): void {
    if (this.canSave()) {
      this.set(this.from(), this.to());
    }
  }

  /** Asks for the password and sets the hours; empty times turn them off. */
  protected set(from: string, to: string): void {
    this.saved.set(false);
    this.change
      .run({ action: 'quietHours', deviceName: '' }, (result) =>
        this.devices.setQuietHours(from, to, result.password),
      )
      .subscribe(() => {
        this.quiet.update((quiet) => quiet && { ...quiet, from, to });
        this.from.set(from);
        this.to.set(to);
        this.saved.set(true);
      });
  }
}
