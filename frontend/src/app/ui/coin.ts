import { Component, input } from '@angular/core';

/** Logo del activo (CoinGecko) o su inicial cuando no hay imagen. */
@Component({
  selector: 'app-coin',
  host: { style: 'display: contents' },
  template: `
    @if (image()) {
      <img [src]="image()" alt="" [class]="'coin ' + extraClass()" loading="lazy" />
    } @else {
      <span [class]="'coin coin-fallback ' + extraClass()" aria-hidden="true">{{ symbol().slice(0, 1) }}</span>
    }
  `,
})
export class Coin {
  readonly image = input('');
  readonly symbol = input('');
  readonly extraClass = input('', { alias: 'size' });
}
