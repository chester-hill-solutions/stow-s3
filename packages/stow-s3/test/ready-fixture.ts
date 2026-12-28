import { spawn } from "node:child_process";
import { once } from "node:events";

export function spawnReadyChild() {
  const child = spawn(process.execPath, ["-e", "process.stdin.resume()"], {
    stdio: ["pipe", "pipe", "pipe", "pipe"],
  });
  const closed = once(child, "close");
  return {
    child,
    pipe: child.stdio[3],
    async close() {
      child.stdin.end();
      await closed;
    },
  };
}
