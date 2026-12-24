import { Component, computed, input } from '@angular/core';

import { Device } from '../devices/devices';
import { Mood } from './notes';
import { Vitals, eyesOf } from './vitals';

/** A point of an eye's gauge, whose scale runs over 240 degrees around the eye's middle. */
function at(cx: number, percent: number, radius: number): string {
  const angle = ((150 + 2.4 * percent) * Math.PI) / 180;
  const x = cx + radius * Math.cos(angle);
  const y = 30 + radius * Math.sin(angle);
  return `${x.toFixed(1)} ${y.toFixed(1)}`;
}

function arc(cx: number, percent: number): string {
  return `M${at(cx, 0, 21)}A21 21 0 ${percent > 75 ? 1 : 0} 1 ${at(cx, percent, 21)}`;
}

/**
 * The bear's eyes as gauges of a device's two main values, such as its CPU and memory, with the
 * values under them; closed while the device is off, and a question mark while nothing is known.
 */
@Component({
  selector: 'app-face',
  template: `
    <svg viewBox="0 0 128 60" aria-hidden="true">
      @if (shut()) {
        <path class="lid" d="M14 28Q32 42 50 28M78 28Q96 42 114 28" />
      } @else {
        @for (eye of eyes(); track eye.cx) {
          <circle class="ball" [attr.cx]="eye.cx" cy="30" r="27" />
          <path class="track" [attr.d]="eye.track" />
          <path class="fill" [class]="eye.level" [attr.d]="eye.fill" />
          <path class="needle" [attr.d]="eye.needle" />
          <circle class="pupil" [attr.cx]="eye.cx" cy="30" r="4" />
        } @empty {
          <circle class="ball" cx="64" cy="30" r="27" />
          <path class="lid" d="M56 24a8 8 0 1 1 11 7c-3 1.3-3 3-3 6M64 43v.5" />
        }
      }
    </svg>
    @if (!shut() && eyes().length > 0) {
      <span class="values">
        @for (eye of eyes(); track eye.cx) {
          <span
            ><b>{{ eye.value }}</b> {{ eye.label }}</span
          >
        }
      </span>
    }
  `,
  styleUrl: './face.css',
})
export class Face {
  readonly device = input.required<Device>();
  readonly vitals = input.required<Vitals>();
  readonly mood = input.required<Mood>();

  protected readonly shut = computed(() => this.mood() === 'off');
  protected readonly eyes = computed(() => {
    const vitals = this.vitals();
    const ids = eyesOf(this.device(), vitals);
    return ids.map((id, i) => {
      const vital = vitals[id]!;
      const cx = ids.length === 1 ? 64 : i === 0 ? 32 : 96;
      return {
        cx,
        ...vital,
        track: arc(cx, 100),
        // Never quite empty, so the gauge's start shows.
        fill: arc(cx, Math.max(1, vital.percent)),
        needle: `M${cx} 30L${at(cx, vital.percent, 15)}`,
      };
    });
  });
}
