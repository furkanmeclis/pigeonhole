import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// Placeholder screen; the real UI (Astryx) is built in Task 12.
function App() {
  return (
    <main style={{ fontFamily: "-apple-system, system-ui, sans-serif", padding: 24 }}>
      <h1>Pigeonhole</h1>
      <p>Arayüz hazırlanıyor.</p>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
