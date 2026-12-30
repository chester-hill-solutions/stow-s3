import { resolve } from "node:path";

const modes = {
  "--verify": { image: "verify", full: true },
  "--site": { image: "site", full: true },
};

export function packagingOptions(args) {
  const flags = new Set(args.filter(arg => arg.startsWith("--")));
  const paths = args.filter(arg => !arg.startsWith("--"));
  if (paths.length > 1) throw new Error("Supply one output directory");
  for (const flag of flags) {
    if (flag !== "--full" && !modes[flag]) throw new Error(`Unknown packaging option: ${flag}`);
  }
  const selected = Object.keys(modes).filter(flag => flags.has(flag));
  if (selected.length > 1) throw new Error(`Choose one image mode: ${selected.join(", ")}`);
  const mode = modes[selected[0]] ?? {};
  const full = flags.has("--full");
  if (mode.full && !full) throw new Error(`${selected[0]} requires --full`);
  return { out: resolve(paths[0] ?? "benchmark/context"), full,
    dockerfile: mode.image ? `benchmark/docker/${mode.image}.Dockerfile` : "benchmark/Dockerfile" };
}
