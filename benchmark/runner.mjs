import { createServer } from "node:http";
import { authorized, jsonBody, respond } from "./http.mjs";

const token = process.env.BENCH_CONTROL_TOKEN;
if (!token) throw new Error("BENCH_CONTROL_TOKEN is required");
const server = createServer(async (request, response) => {
  try {
    if (request.url === "/health") return respond(response, 200, { ready: true });
    if (!authorized(request, token)) return respond(response, 401, { error: "unauthorized" });
    if (request.method === "GET" && request.url === "/status") return respond(response, 200, { running: false, available: false });
    if (request.method !== "POST" || request.url !== "/run") return respond(response, 404, { error: "unknown route" });
    const { profile = "smoke" } = await jsonBody(request);
    if (!["smoke", "comparison", "regression"].includes(profile)) return respond(response, 400, { error: "unknown profile" });
    return respond(response, 501, { error: "This profile requires the historical comparison image" });
  } catch (error) { respond(response, 500, { error: error.message }); }
});
server.listen(Number(process.env.PORT ?? 8082), "::", ()=>console.log("Benchmark runner ready"));
function shutdown() { server.close(()=>process.exit(0)); }
process.once("SIGTERM", shutdown);
process.once("SIGINT", shutdown);
