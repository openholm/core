import { QueryClient } from "@tanstack/react-query";
import { ApiError } from "../api/errors";

// A 4xx answer is final (a 401 also opens the session dialog once), so only network and 5xx failures are retried.
export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: (count, error) => !(error instanceof ApiError && error.status < 500) && count < 2,
        refetchOnWindowFocus: false,
      },
    },
  });
}
