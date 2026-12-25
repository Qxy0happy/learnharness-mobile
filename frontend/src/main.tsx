import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
import { createWailsBridge } from "./bridge/real";
import "./styles.css";

const bridge = createWailsBridge();

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <App bridge={bridge} />
  </React.StrictMode>,
);
