import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App';
import { AuthProvider } from './auth/AuthContext';
import { RouterProvider } from './lib/router';
import './ds/css/tokens.css';
import './ds/css/base.css';
import './ds/css/components.css';
import './ds/css/lk.css';
import './ds/css/admin.css';
import './ds/css/tma.css';
import './app.css';
import './landing.css';
import { readStoredTheme } from './ds/ui';

document.documentElement.dataset.theme = readStoredTheme();

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <RouterProvider>
      <AuthProvider>
        <App />
      </AuthProvider>
    </RouterProvider>
  </StrictMode>,
);
