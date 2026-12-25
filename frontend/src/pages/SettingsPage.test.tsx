import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { SettingsView } from "../bridge/types";
import { createFakeBridge } from "../test/fakeBridge";
import { renderApp } from "../test/render";

function baseSettings(overrides: Partial<SettingsView> = {}): SettingsView {
  return {
    providers: [
      {
        provider: "openai-compatible",
        label: "OpenAI-compatible",
        baseUrl: "",
        defaultBaseUrl: "https://api.openai.com/v1",
        hasApiKey: false,
      },
      {
        provider: "anthropic",
        label: "Anthropic",
        baseUrl: "",
        defaultBaseUrl: "https://api.anthropic.com",
        hasApiKey: false,
      },
    ],
    readiness: {
      ready: false,
      code: "model_missing",
      message: "Choose a model in Settings before starting a Turn.",
    },
    ...overrides,
  };
}

function renderSettings(options: Parameters<typeof createFakeBridge>[0] = {}) {
  const bridge = createFakeBridge(options);
  const rendered = renderApp(bridge, { path: "/settings" });
  return { bridge, ...rendered };
}

describe("Settings page", () => {
  it("loads settings and shows the readiness message and provider choices", async () => {
    const { bridge } = renderSettings();

    expect(await screen.findByRole("heading", { name: "Settings" })).toBeInTheDocument();
    expect(await screen.findByRole("status", { name: "Readiness" })).toHaveTextContent(
      "Choose a model in Settings before starting a Turn.",
    );
    expect(screen.getByRole("radio", { name: "OpenAI-compatible" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Anthropic" })).not.toBeChecked();
    expect(screen.getByText("No API key saved.")).toBeInTheDocument();
    expect(screen.getByText("No default model saved.")).toBeInTheDocument();
    expect(bridge.calls.some((call) => call.method === "getSettings")).toBe(true);
  });

  it("saves provider choice and base URL and shows the standard endpoint hint", async () => {
    const { bridge, user } = renderSettings();
    await screen.findByRole("radio", { name: "Anthropic" });

    await user.click(screen.getByRole("radio", { name: "Anthropic" }));
    const baseUrl = screen.getByLabelText("Base URL");
    expect(baseUrl).toHaveAttribute("placeholder", "https://api.anthropic.com");
    expect(screen.getByText(/Leave blank to use the standard endpoint/i)).toBeInTheDocument();

    await user.type(baseUrl, "https://llm.example.com/v1/");
    await user.click(screen.getByRole("button", { name: "Save provider" }));

    expect(await screen.findByText("Provider saved.")).toBeInTheDocument();
    expect(bridge.calls.find((call) => call.method === "saveProviderConfig")?.args).toEqual([
      { provider: "anthropic", baseUrl: "https://llm.example.com/v1/" },
    ]);
    expect(screen.getByLabelText("Base URL")).toHaveValue("https://llm.example.com/v1");

    await user.click(screen.getByRole("radio", { name: "OpenAI-compatible" }));
    expect(screen.getByLabelText("Base URL")).toHaveValue("");
    await user.click(screen.getByRole("radio", { name: "Anthropic" }));
    expect(screen.getByLabelText("Base URL")).toHaveValue("https://llm.example.com/v1");
  });

  it("shows provider save errors inline", async () => {
    const { bridge, user } = renderSettings();
    bridge.failNext("saveProviderConfig", {
      code: "invalid_input",
      message: "base URL must be a valid http:// or https:// address",
    });
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    await user.type(screen.getByLabelText("Base URL"), "not a url");
    await user.click(screen.getByRole("button", { name: "Save provider" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "base URL must be a valid http:// or https:// address",
    );
    expect(screen.queryByText("Provider saved.")).not.toBeInTheDocument();
  });

  it("saves, masks, replaces and deletes the API key without ever rendering plaintext", async () => {
    const { bridge, user } = renderSettings();
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    const keyInput = screen.getByLabelText("API key");
    expect(keyInput).toHaveAttribute("type", "password");
    await user.type(keyInput, "sk-secret-1234");
    await user.click(screen.getByRole("button", { name: "Save API key" }));

    expect(await screen.findByText("Saved key: ••••••••1234")).toBeInTheDocument();
    expect(screen.getByLabelText("API key")).toHaveValue("");
    expect(document.body.textContent).not.toContain("sk-secret-1234");
    expect(bridge.calls.find((call) => call.method === "saveAPIKey")?.args).toEqual([
      "openai-compatible",
      "sk-secret-1234",
    ]);

    await user.type(screen.getByLabelText("API key"), "sk-replacement-9999");
    await user.click(screen.getByRole("button", { name: "Save API key" }));
    expect(await screen.findByText("Saved key: ••••••••9999")).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("sk-replacement-9999");
    expect(document.body.textContent).not.toContain("••••••••1234");

    await user.click(screen.getByRole("button", { name: "Delete API key" }));
    expect(await screen.findByText("No API key saved.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete API key" })).not.toBeInTheDocument();
    expect(bridge.calls.find((call) => call.method === "deleteAPIKey")?.args).toEqual([
      "openai-compatible",
    ]);
  });

  it("shows API key save errors inline and keeps the typed key", async () => {
    const { bridge, user } = renderSettings();
    bridge.failNext("saveAPIKey", {
      code: "storage_error",
      message: "Could not save the API key in secure storage.",
    });
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    await user.type(screen.getByLabelText("API key"), "sk-keep-me");
    await user.click(screen.getByRole("button", { name: "Save API key" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Could not save the API key in secure storage.",
    );
    expect(screen.getByLabelText("API key")).toHaveValue("sk-keep-me");
  });

  it("fetches models, selects one, and saves the default model", async () => {
    const { bridge, user } = renderSettings();
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    await user.click(screen.getByRole("button", { name: "Fetch models" }));

    const modelRadio = await screen.findByRole("radio", { name: /GPT-4o mini/ });
    expect(bridge.calls.find((call) => call.method === "fetchModels")?.args).toEqual([
      "openai-compatible",
    ]);
    await user.click(modelRadio);
    expect(screen.getByLabelText("Model ID")).toHaveValue("gpt-4o-mini");

    await user.click(screen.getByRole("button", { name: "Save default model" }));
    expect(
      await screen.findByText("Default model: gpt-4o-mini (OpenAI-compatible)"),
    ).toBeInTheDocument();
    expect(bridge.calls.find((call) => call.method === "setDefaultModel")?.args).toEqual([
      { provider: "openai-compatible", modelId: "gpt-4o-mini" },
    ]);
    // Model saved but no key yet: readiness explains the next step.
    expect(screen.getByRole("status", { name: "Readiness" })).toHaveTextContent(
      "Add an API key for OpenAI-compatible in Settings before starting a Turn.",
    );
  });

  it("shows an actionable fetch error and still allows manual model entry", async () => {
    const { bridge, user } = renderSettings();
    bridge.setModels("openai-compatible", {
      code: "provider_error",
      message: "Could not reach the provider.",
    });
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    await user.click(screen.getByRole("button", { name: "Fetch models" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Could not reach the provider.");
    expect(alert.textContent).toMatch(/enter a model ID manually/i);

    const modelInput = screen.getByLabelText("Model ID");
    expect(modelInput).toBeEnabled();
    await user.type(modelInput, "custom-model-v1");
    await user.click(screen.getByRole("button", { name: "Save default model" }));

    expect(
      await screen.findByText("Default model: custom-model-v1 (OpenAI-compatible)"),
    ).toBeInTheDocument();
    expect(bridge.calls.find((call) => call.method === "setDefaultModel")?.args).toEqual([
      { provider: "openai-compatible", modelId: "custom-model-v1" },
    ]);
  });

  it("shows default model save errors inline", async () => {
    const { bridge, user } = renderSettings();
    bridge.failNext("setDefaultModel", {
      code: "invalid_input",
      message: "Choose a provider and enter a model ID.",
    });
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    await user.click(screen.getByRole("button", { name: "Save default model" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Choose a provider and enter a model ID.",
    );
  });

  it("updates readiness from key-missing to ready once the key is saved", async () => {
    const settings = baseSettings({
      defaultModel: { provider: "openai-compatible", modelId: "gpt-4o-mini" },
    });
    const { user } = renderSettings({ settings });
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    const banner = screen.getByRole("status", { name: "Readiness" });
    expect(banner).toHaveTextContent(
      "Add an API key for OpenAI-compatible in Settings before starting a Turn.",
    );

    await user.type(screen.getByLabelText("API key"), "sk-valid-key");
    await user.click(screen.getByRole("button", { name: "Save API key" }));

    await waitFor(() =>
      expect(screen.getByRole("status", { name: "Readiness" })).toHaveTextContent(
        "Ready to start a Turn with OpenAI-compatible · gpt-4o-mini.",
      ),
    );
  });

  it("shows a base URL readiness error from stored settings", async () => {
    const settings = baseSettings({
      providers: [
        {
          provider: "openai-compatible",
          label: "OpenAI-compatible",
          baseUrl: "not a url",
          defaultBaseUrl: "https://api.openai.com/v1",
          hasApiKey: true,
          maskedApiKey: "••••••••abcd",
        },
        {
          provider: "anthropic",
          label: "Anthropic",
          baseUrl: "",
          defaultBaseUrl: "https://api.anthropic.com",
          hasApiKey: false,
        },
      ],
      defaultModel: { provider: "openai-compatible", modelId: "gpt-4o-mini" },
    });
    renderSettings({ settings });
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    expect(screen.getByRole("status", { name: "Readiness" }).textContent).toMatch(
      /base URL in Settings is not valid/i,
    );
    expect(screen.getByText("Saved key: ••••••••abcd")).toBeInTheDocument();
  });

  it("shows a plain-language load error with retry", async () => {
    const bridge = createFakeBridge();
    bridge.failNext("getSettings", {
      code: "storage_error",
      message: "Could not read your settings.",
    });
    const { user } = renderApp(bridge, { path: "/settings" });

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not read your settings.");
    await user.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("radio", { name: "OpenAI-compatible" })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("navigates back to the Session list", async () => {
    const { user } = renderSettings();
    await screen.findByRole("radio", { name: "OpenAI-compatible" });

    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByRole("heading", { name: "Sessions" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/");
  });
});
