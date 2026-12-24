import "@fontsource-variable/onest";
import "@fontsource-variable/jetbrains-mono";
import "./styles/tokens.css";
import "./styles/base.css";

import { QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter, RouterProvider } from "react-router";
import { App } from "./app/App";
import { createQueryClient } from "./app/queryClient";
import { applyStoredSiteBrand } from "./brand/apply";
import { applyStoredTheme } from "./shell/theme";

// Before React renders, so the first paint already has the chosen theme (the CSP forbids an inline script for this).
applyStoredTheme();
// Same for the site's brand kept from the last load; the manifest confirms or drops it once it arrives.
applyStoredSiteBrand(window.location.pathname);

const queryClient = createQueryClient();
// A data router (not <BrowserRouter>) so screens can block navigation while they hold unsaved changes.
const router = createBrowserRouter([{ path: "*", element: <App /> }]);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
