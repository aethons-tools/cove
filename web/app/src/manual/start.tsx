import "../look/tokens.css";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { shouldRetry } from "../api/client";
import { cssVariables, theme } from "../theme";
import { applyAccent, watchAccent } from "../look/accent";
import { ManualApp } from "./ManualApp";

// start renders the manual into el: /app/manual/, the help book for anyone
// signed in (the server keeps it behind sign-in).
export function start(el: HTMLElement): void {
  // The saved accent before the first render, so the page never flashes jam,
  // and the one another tab picks from then on.
  applyAccent();
  watchAccent();
  const text = document.getElementById("jam-bootstrap")?.textContent;
  const { brand } = text ? (JSON.parse(text) as { brand: string }) : { brand: "" };
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: shouldRetry } } });
  createRoot(el).render(
    <StrictMode>
      <MantineProvider theme={theme} cssVariablesResolver={cssVariables} defaultColorScheme="auto">
        <QueryClientProvider client={client}>
          <ManualApp brand={brand} />
        </QueryClientProvider>
      </MantineProvider>
    </StrictMode>,
  );
}
