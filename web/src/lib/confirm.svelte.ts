/** A confirmation as a promise, answered by the one ConfirmDialog in the
 *  layout: `if (!(await ask({ title: 'Delete this?', danger: true }))) return;`
 *
 *  `choose` is the same dialog with a third answer, for a question with two
 *  ways forward and one way back: "Save your changes?" Save / Discard / Keep
 *  editing. */
export interface ConfirmOptions {
  title: string;
  body?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
}

export interface ChoiceOptions extends ConfirmOptions {
  /** The other way forward, between Cancel and Confirm. */
  alternativeLabel: string;
}

export type Answer = 'confirm' | 'alternative' | 'cancel';

class ConfirmStore {
  pending = $state<(ConfirmOptions & { alternativeLabel?: string; resolve: (answer: Answer) => void }) | null>(null);

  choose(options: ConfirmOptions & { alternativeLabel?: string }): Promise<Answer> {
    return new Promise((resolve) => {
      this.pending?.resolve('cancel');
      this.pending = { ...options, resolve };
    });
  }

  settle(answer: Answer) {
    this.pending?.resolve(answer);
    this.pending = null;
  }
}

export const confirmDialog = new ConfirmStore();
export const ask = (options: ConfirmOptions) => confirmDialog.choose(options).then((answer) => answer === 'confirm');
export const choose = (options: ChoiceOptions) => confirmDialog.choose(options);
