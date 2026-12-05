// The stock helper creates its own Cordis context and does not read DSH's
// extension config. Install the task provider only in that executable.
import { registerHooks } from "node:module";
import { SshRpcPeer } from "@deepseek-ai/dsh-ssh/protocol";
import { processIdSchema } from "@deepseek-ai/dsh-ssh/schemas";
import { launchId, preserveProcess } from "./task-runtime.mjs";

const helper = import.meta.resolve("./node_modules/@deepseek-ai/dsh-ssh/lib/helper.js");
const provider = import.meta.resolve("./task-runtime.mjs");
registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL === helper && specifier === "@deepseek-ai/dsh-subprocess-local") {
      return next(provider, context);
    }
    return next(specifier, context);
  },
});

// Adapter for the pinned helper RPC handler, not a change to the wire
// framing or to the handlers for native operations.
const receive = SshRpcPeer.prototype.receive;
const installed = new WeakSet();
SshRpcPeer.prototype.receive = function (frame) {
  if (this.input === process.stdin && this.output === process.stdout && !installed.has(this)) {
    const handle = this.handler;
    this.handler = async (method, params, signal) => {
      if (method === "process.start") {
        return launchId.run(params?.id, () => handle(method, params, signal));
      }
      if (method === "aries.process.preserve") {
        signal.throwIfAborted();
        preserveProcess(processIdSchema.parse(params?.id));
        return null;
      }
      return handle(method, params, signal);
    };
    installed.add(this);
  }
  return receive.call(this, frame);
};
