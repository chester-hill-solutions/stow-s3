import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';

// One request at a time. Never retry a save on a replacement process:
// only the original native session knows its observation.
export function draftEditor(command, args, options, onClose) {
  const transport = new StdioClientTransport({
    command, args, stderr: 'ignore', maxBufferSize: options.maxBuffer,
  });
  let pending, closing, expiry;
  let expires = Date.now() + 300_000;
  let id = 0;

  function close() {
    if (!closing) {
      clearTimeout(expiry);
      pending?.reject(new Error('Editor closed'));
      closing = transport.close().finally(onClose);
    }
    return closing;
  }

  transport.onclose = transport.onerror = () => { void close(); };
  transport.onmessage = (message) => {
    if (!pending || message.id !== id || !message.result?.structuredContent) {
      void close();
      return;
    }
    const { resolve } = pending;
    pending = undefined;
    resolve(message.result.structuredContent);
  };

  async function call(name, fields, signal) {
    signal.throwIfAborted();
    if (pending || closing || Date.now() >= expires) throw new Error('Editor unavailable');
    const deadline = setTimeout(close, options.timeout);
    signal.addEventListener('abort', close, { once: true });
    try {
      const response = new Promise((resolve, reject) => { pending = { resolve, reject }; });
      const message = {
        jsonrpc: '2.0', id: ++id, method: 'tools/call',
        params: { name: `stow_workspace_file_${name}`, arguments: fields },
      };
      const start = id === 1 ? transport.start() : Promise.resolve();
      start.then(() => {
        if (!closing) return transport.send(message);
      }).catch(close);
      return await response;
    } finally {
      clearTimeout(deadline);
      signal.removeEventListener('abort', close);
      pending = undefined;
    }
  }

  function expireAt(timestamp) {
    // Overlapping drafts cannot extend the workspace lock indefinitely.
    const next = Math.min(expires, Date.parse(timestamp));
    const remaining = next - Date.now();
    if (!(remaining > 0) || closing) throw new Error('Observation expired');
    expires = next;
    clearTimeout(expiry);
    expiry = setTimeout(close, remaining);
  }

  return { call, close, expireAt };
}
