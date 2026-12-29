import { type EmbeddedHost } from "./embedded.js";
import { type WorkerEndpoint } from "./worker-protocol.js";
import type { AsyncEmbeddedHost, WorkerHostOptions } from "./worker-host.js";
/** Started mutations finish; a declined acquisition is released before returning admission. */
export declare function serveEmbeddedWorker(endpoint: WorkerEndpoint, host: Promise<EmbeddedHost | AsyncEmbeddedHost>, options?: WorkerHostOptions): () => void;
//# sourceMappingURL=worker-server.d.ts.map