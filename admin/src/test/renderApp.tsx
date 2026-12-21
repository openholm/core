import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { App } from "../app/App";
import { createQueryClient } from "../app/queryClient";

// A data router, like the real app: useBlocker only works under one.
export function renderTree(ui: ReactNode, path = "/", client: QueryClient = createQueryClient()) {
  const router = createMemoryRouter([{ path: "*", element: ui }], { initialEntries: [path] });
  const result = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { ...result, router };
}

export function renderApp(path = "/") {
  return renderTree(<App />, path);
}
