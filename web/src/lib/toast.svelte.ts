/** Toasts: the result of an action, said once and gone.
 *
 * For "Saved", "Shared with Dana", "Token revoked". Not for validation, which
 * belongs beside the field, and not for the version conflict, which has to
 * stay next to the editor until it is dealt with. Errors persist until
 * dismissed; everything else clears itself. */
export type ToastKind = 'success' | 'info' | 'error';

export interface Toast {
  id: number;
  kind: ToastKind;
  message: string;
}

class ToastStore {
  items = $state<Toast[]>([]);
  #seq = 0;

  push(message: string, kind: ToastKind = 'success', ms = kind === 'error' ? 0 : 4000): number {
    const id = ++this.#seq;
    this.items = [...this.items, { id, kind, message }];
    if (ms > 0) setTimeout(() => this.dismiss(id), ms);
    return id;
  }

  dismiss(id: number) {
    this.items = this.items.filter((t) => t.id !== id);
  }

  success = (message: string) => this.push(message, 'success');
  info = (message: string) => this.push(message, 'info');
  error = (message: string) => this.push(message, 'error');
}

export const toast = new ToastStore();
