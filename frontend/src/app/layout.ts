import { Injectable, signal } from '@angular/core';

/** Pedido de ir a una sección del inicio (`n` distingue dos pedidos iguales seguidos). */
export interface SectionRequest {
  id: string;
  n: number;
}

/**
 * Navegación y movimiento compartidos: alto de la cabecera fija, sección marcada en el
 * menú y desplazamiento suave hacia una sección (DESIGN.md § 4 «Navegación y scroll»).
 */
@Injectable({ providedIn: 'root' })
export class Layout {
  readonly headerHeight = signal(108);
  readonly currentSection = signal('mercado');
  /** La pestaña «Favoritos» de la tabla está activa (marca la navegación inferior). */
  readonly favoritesActive = signal(false);
  /** Último pedido de sección hecho desde la cabecera; el inicio lo atiende al montarse. */
  readonly sectionRequest = signal<SectionRequest | null>(null);
  /** Posición del inicio al irse a otra página, para volver al mismo lugar. */
  homeScrollY = 0;
  private flashHandle: number | undefined;
  private requests = 0;

  get reducedMotion(): boolean {
    return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
  }

  requestSection(id: string): void {
    this.sectionRequest.set({ id, n: ++this.requests });
  }

  /**
   * Desplazamiento suave hacia una sección. Si se va hacia arriba la barra reaparece,
   * así que se deja su alto de margen; hacia abajo se esconde y alcanza un margen chico.
   */
  goTo(id: string, sections: readonly string[], event?: Event): boolean {
    const target = document.getElementById(id);
    if (!target) {
      return false;
    }
    event?.preventDefault();
    const top = target.getBoundingClientRect().top + window.scrollY;
    const goingUp = top < window.scrollY;
    const offset = goingUp ? this.headerHeight() + 16 : 16;
    window.scrollTo({ top: Math.max(0, top - offset), behavior: this.reducedMotion ? 'auto' : 'smooth' });
    history.replaceState(history.state, '', `/#${id}`);
    if (sections.includes(id)) {
      this.currentSection.set(id);
    }
    target.classList.remove('is-target');
    void target.offsetWidth;
    target.classList.add('is-target');
    if (this.flashHandle !== undefined) {
      window.clearTimeout(this.flashHandle);
    }
    this.flashHandle = window.setTimeout(() => target.classList.remove('is-target'), 1400);
    return true;
  }

  scrollToTop(): void {
    window.scrollTo({ top: 0, behavior: this.reducedMotion ? 'auto' : 'smooth' });
  }
}
