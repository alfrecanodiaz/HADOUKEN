import { Component, input } from '@angular/core';
import { formatAbsPercent, trendDirection } from '../format';

/**
 * Variación con triángulo y texto oculto «sube»/«baja» (`.trend`, DESIGN.md § 3):
 * nunca se distingue solo por color.
 */
@Component({
  selector: 'app-trend',
  host: { style: 'display: contents' },
  template: `
    <span [class]="'trend trend-' + direction()">
      @switch (direction()) {
        @case ('up') { <span class="trend-mark" aria-hidden="true">▲</span><span class="visually-hidden">sube </span> }
        @case ('down') { <span class="trend-mark" aria-hidden="true">▼</span><span class="visually-hidden">baja </span> }
      }
      {{ text() }}
    </span>
  `,
})
export class Trend {
  readonly value = input.required<number>();
  protected direction = () => trendDirection(this.value());
  protected text = () => formatAbsPercent(this.value());
}
