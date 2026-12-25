import { memo } from "react";
import { cjk } from "@streamdown/cjk";
import { createMathPlugin } from "@streamdown/math";
import remarkBreaks from "remark-breaks";
import {
  defaultRehypePlugins,
  Streamdown,
  type PluginConfig,
  type StreamdownProps,
} from "streamdown";
import "katex/dist/katex.min.css";
import "./session.css";

const math = createMathPlugin({ singleDollarTextMath: true });

const plugins = {
  cjk: {
    ...cjk,
    remarkPluginsAfter: [...cjk.remarkPluginsAfter, remarkBreaks],
  },
  math,
} as unknown as PluginConfig;

// Keep Streamdown's raw → sanitize → harden pipeline, but block remote images
// authored by the model so rendering prose cannot leak a request to a remote
// host. Links keep Streamdown's sanitized URL policy.
const [hardenPlugin, hardenOptions] = defaultRehypePlugins.harden as [
  unknown,
  Record<string, unknown>,
];
const rehypePlugins = Object.values({
  ...defaultRehypePlugins,
  harden: [hardenPlugin, { ...hardenOptions, allowedImagePrefixes: [] }],
}) as NonNullable<StreamdownProps["rehypePlugins"]>;

const remend = { htmlTags: false } as const;

export interface MarkdownProps {
  text: string;
  /** Repair incomplete Markdown only while a Turn is still streaming. */
  streaming?: boolean;
  className?: string;
}

/**
 * The single Markdown + math renderer for the Session page: GFM, single-dollar
 * KaTeX math, CJK-friendly line breaking, remote images blocked, and streaming
 * repair enabled only while streaming.
 */
export const Markdown = memo(function Markdown({
  text,
  streaming = false,
  className,
}: MarkdownProps) {
  return (
    <div className={className ? `lh-prose ${className}` : "lh-prose"}>
      <Streamdown
        mode={streaming ? "streaming" : "static"}
        parseIncompleteMarkdown={streaming}
        plugins={plugins}
        rehypePlugins={rehypePlugins}
        linkSafety={{ enabled: false }}
        remend={remend}
      >
        {text}
      </Streamdown>
    </div>
  );
});
