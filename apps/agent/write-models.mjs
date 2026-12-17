// OpenCode 1.19 lists only the models written into its config. This copies the gateway catalog in before startup.

import { readFile, writeFile } from "node:fs/promises"
import { homedir } from "node:os"
import { join } from "node:path"

const { LLM_BASE_URL, LLM_API_KEY } = process.env

const response = await fetch(`${LLM_BASE_URL.replace(/\/+$/, "")}/models`, {
  headers: { Authorization: `Bearer ${LLM_API_KEY}` },
  signal: AbortSignal.timeout(10_000),
})
if (!response.ok) throw new Error(`Model catalog request failed: HTTP ${response.status}`)

const { data } = await response.json()
const models = Object.fromEntries(data.map(({ id, name, specifications }) => [id, { name, ...specifications }]))

const template = await readFile(new URL("opencode.jsonc", import.meta.url), "utf8")
await writeFile(
  join(homedir(), ".config/opencode/opencode.jsonc"),
  template.replace("__IR_AGENT_MODELS__", () => JSON.stringify(models)),
)
