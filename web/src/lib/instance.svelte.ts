import { api } from './api';
import type { Instance } from './types';

/** Which CoDNA this is, asked once per page load: it changes only when the
 *  server is reconfigured and restarted. */
class InstanceStore {
  current = $state.raw<Instance | null>(null);
  error = $state<string | null>(null);
  /** The one request, kept once it answers. Not reactive, unlike `current`:
   *  an effect that calls load() must not run again when the answer lands,
   *  or it repeats everything else it fetched alongside. */
  #pending: Promise<Instance | null> | null = null;

  load(): Promise<Instance | null> {
    this.#pending ??= api
      .instance()
      .then((i) => (this.current = i))
      .catch((err) => {
        this.error = err instanceof Error ? err.message : String(err);
        this.#pending = null;
        return null;
      });
    return this.#pending;
  }
}

export const instance = new InstanceStore();
