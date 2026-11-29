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
import { DeviceService, InternetCheck } from './devices';

/** A target as the hub takes it: a host name or IP address, then a port. */
const TARGET = /^(?:[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?|\[[0-9A-Fa-f:.]+\]):(\d{1,5})$/;

/** Whether text is a target the hub takes: host:port, with a port from 1 to 65535. */
export function validTarget(text: string): boolean {
  const port = TARGET.exec(text.trim())?.[1];
  return port !== undefined && Number(port) >= 1 && Number(port) <= 65535;
}

/**
 * Chooses the targets of the internet check, with the password: the hub checks its own connection
 * with them and tells every device it collects from.
 */
@Component({
  selector: 'app-internet-check-dialog',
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
    <h2 mat-dialog-title>{{ i18n.t('internetCheck.title') }}</h2>
    <mat-dialog-content>
      <p class="hint">{{ i18n.t('internetCheck.hint') }}</p>
      @if (failed()) {
        <p class="error" role="alert">{{ i18n.t('internetCheck.failed') }}</p>
      } @else if (check(); as check) {
        <p class="hint">
          {{ i18n.t(check.chosen ? 'internetCheck.chosen' : 'internetCheck.defaults') }}
        </p>
        <form (submit)="$event.preventDefault(); save()">
          @for (target of targets(); track $index; let i = $index) {
            <div class="target">
              <mat-form-field>
                <mat-label>{{ i18n.t('internetCheck.target', { number: i + 1 }) }}</mat-label>
                <input
                  matInput
                  [name]="'target-' + i"
                  autocomplete="off"
                  spellcheck="false"
                  maxlength="260"
                  [value]="target"
                  (input)="edit(i, $any($event.target).value)"
                />
                @if (target.trim() !== '' && !valid(target)) {
                  <mat-hint class="error">{{ i18n.t('internetCheck.invalid') }}</mat-hint>
                } @else {
                  <mat-hint>{{ i18n.t('internetCheck.targetHint') }}</mat-hint>
                }
              </mat-form-field>
              @if (targets().length > 1) {
                <button
                  mat-icon-button
                  type="button"
                  [attr.aria-label]="i18n.t('internetCheck.remove', { number: i + 1 })"
                  [title]="i18n.t('internetCheck.remove', { number: i + 1 })"
                  (click)="remove(i)"
                >
                  ×
                </button>
              }
            </div>
          }
          <div class="buttons">
            @if (targets().length < check.max) {
              <button mat-button type="button" (click)="add()">
                {{ i18n.t('internetCheck.add') }}
              </button>
            }
            @if (check.chosen) {
              <button mat-button type="button" [disabled]="change.busy()" (click)="useDefaults()">
                {{ i18n.t('internetCheck.useDefaults') }}
              </button>
            }
            <button mat-stroked-button type="submit" [disabled]="change.busy() || !canSave()">
              {{ i18n.t('internetCheck.save') }}
            </button>
          </div>
        </form>
        @if (saved()) {
          <p class="hint" role="status">{{ i18n.t('internetCheck.saved') }}</p>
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
    form {
      flex-direction: column;
      align-items: stretch;
    }
    .target {
      display: flex;
      align-items: baseline;
      gap: 0.25rem;
    }
    .buttons {
      display: flex;
      flex-wrap: wrap;
      justify-content: flex-end;
      gap: 0.5rem;
      margin: 0.5rem 0 0.75rem;
    }
  `,
})
export class InternetCheckDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  protected readonly change = inject(DeviceChange);

  /** What the hub told; null until it is read. */
  protected readonly check = signal<InternetCheck | null>(null);
  protected readonly failed = signal(false);
  /** The targets as typed in, one per field. */
  protected readonly targets = signal<string[]>([]);
  /** Set once targets were saved in this dialog. */
  protected readonly saved = signal(false);

  /** Whether the targets typed in can be saved: each is host:port, and they differ from now. */
  protected readonly canSave = computed(() => {
    const typed = this.typed();
    const check = this.check();
    return (
      check !== null &&
      typed.length > 0 &&
      typed.length <= check.max &&
      typed.every(validTarget) &&
      typed.join(',') !== check.targets.join(',')
    );
  });

  protected readonly valid = validTarget;

  constructor() {
    this.devices
      .internetCheck()
      .pipe(takeUntilDestroyed())
      .subscribe({
        next: (check) => this.show(check),
        error: () => this.failed.set(true),
      });
  }

  protected edit(index: number, value: string): void {
    this.targets.update((list) => list.map((t, i) => (i === index ? value : t)));
    this.saved.set(false);
  }

  protected add(): void {
    this.targets.update((list) => [...list, '']);
  }

  protected remove(index: number): void {
    this.targets.update((list) => list.filter((_, i) => i !== index));
    this.saved.set(false);
  }

  /** Asks for the password and saves the targets typed in. */
  protected save(): void {
    if (this.canSave()) {
      this.choose(this.typed());
    }
  }

  /** Asks for the password and goes back to the default targets. */
  protected useDefaults(): void {
    this.choose([]);
  }

  /** The targets typed in, without the empty fields. */
  private typed(): string[] {
    return this.targets()
      .map((t) => t.trim())
      .filter((t) => t !== '');
  }

  private choose(targets: string[]): void {
    const check = this.check();
    this.saved.set(false);
    this.change
      .run({ action: 'internetCheck', deviceName: '' }, (result) =>
        this.devices.setInternetCheck(targets, result.password),
      )
      .subscribe(() => {
        if (check) {
          this.show(
            targets.length > 0
              ? { ...check, targets, chosen: true }
              : { ...check, targets: check.defaults, chosen: false },
          );
        }
        this.saved.set(true);
      });
  }

  private show(check: InternetCheck): void {
    this.check.set(check);
    this.targets.set([...check.targets]);
  }
}
