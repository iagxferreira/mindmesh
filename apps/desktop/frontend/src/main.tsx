import React from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import "@fontsource/geist/400.css";
import "@fontsource/geist/500.css";
import "@fontsource/geist/600.css";
import "./style.css";

async function start() {
  // Vite eliminates this branch AND its module from production output.
  if (import.meta.env.MODE === "test") await import("../e2e/adapter");
  createRoot(document.getElementById("root")!).render(
    <React.StrictMode>
      <App />
    </React.StrictMode>,
  );
}
void start();
