import { Routes } from '@angular/router';
import { HomePage } from './pages/home/home';
import { AssetPage } from './pages/asset/asset';
import { PortfolioPage } from './pages/portfolio/portfolio';
import { AlertsPage } from './pages/alerts/alerts';

/**
 * Rutas del SPA. El backend sirve index.html en cualquier ruta sin extensión
 * (spaHandler en internal/httpapi), así que se pueden abrir y compartir directo.
 */
export const routes: Routes = [
  { path: '', component: HomePage, title: 'Hadouken · Cripto y divisas, en claro' },
  { path: 'moneda/:id', component: AssetPage },
  { path: 'cartera', component: PortfolioPage },
  { path: 'alertas', component: AlertsPage },
  { path: '**', redirectTo: '' },
];
