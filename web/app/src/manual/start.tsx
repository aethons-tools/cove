import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { shouldRetry } from "../api/client";
import { theme } from "../theme";
import { ManualApp } from "./ManualApp";

// start renders the manual into el: /app/manual/, the help book for anyone
// signed in (the server keeps it behind sign-in).
export function start(el: HTMLElement): void {
  const text = document.getElementById("jam-bootstrap")?.textContent;
  const { brand } = text ? (JSON.parse(text) as { brand: string }) : { brand: "" };
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: shouldRetry } } });
  createRoot(el).render(
    <StrictMode>
      <MantineProvider theme={theme} defaultColorScheme="auto">
        <QueryClientProvider client={client}>
          <ManualApp brand={brand} />
        </QueryClientProvider>
      </MantineProvider>
    </StrictMode>,
  );
}
