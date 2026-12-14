// Shared by the test files; not part of the bundle (nothing the entry
// point imports reaches it).
import { vi } from "vitest";
import { Twillingate, type InitOptions } from "./twillingate";

export const URL_BASE = "https://collector.example.com";

/** One request the SDK sent, as a test's fetch stub records it. */
export interface Sent {
  url?: string;
  body: { key: string; attributes: Record<string, unknown>; events: Array<Record<string, unknown>> };
}

/** An instance inited with a test key, sending only on flush(), without the automatic pageview. */
export function tg(opts: Partial<InitOptions> = {}, name?: string): Twillingate {
  const t = new Twillingate(name);
  t.init({ key: "ak_test", flushInterval: 0, autoPageviews: false, ...opts });
  return t;
}

/** Runs every timer, then lets fetch promise callbacks (store-on-failure) settle. */
export async function drain(): Promise<void> {
  await vi.runAllTimersAsync();
  await vi.waitFor(() => {});
}

/** A script tag as the snippet is loaded: the collector's bundle URL plus `attrs`. */
export function scriptTag(attrs: Record<string, string>): HTMLScriptElement {
  const s = document.createElement("script");
  s.src = URL_BASE + "/js/twillingate.js";
  for (const [k, v] of Object.entries(attrs)) s.setAttribute(k, v);
  return s;
}

interface WireBatch {
  body: { attributes: Record<string, unknown>; events: Array<{ attributes?: unknown }> };
}

/**
 * What the collector stores for each event of a sent batch: the batch's
 * attributes under the event's own, a null removing the key. The SDK moves
 * values every event shares up to the batch (hoistShared), so assertions
 * about an event's data read this, not the event's wire attributes.
 */
export function storedEvents(batch: WireBatch): Record<string, unknown>[] {
  return batch.body.events.map((e) => {
    const merged: Record<string, unknown> = { ...batch.body.attributes, ...(e.attributes as Record<string, unknown>) };
    for (const key of Object.keys(merged)) if (merged[key] === null) delete merged[key];
    return merged;
  });
}
