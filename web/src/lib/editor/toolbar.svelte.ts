/** What the selection toolbar shows as pressed, kept current by the editor
 *  as the selection moves. A rune-backed object, so the toolbar component
 *  re-renders on its own. */
export interface ToolbarState {
  bold: boolean;
  italic: boolean;
  strike: boolean;
  code: boolean;
  heading: number;
}

export type ToolbarAction = 'bold' | 'italic' | 'strike' | 'code' | 'link' | 'h1' | 'h2' | 'h3' | 'comment' | 'ask' | 'escape';

export function toolbarState(): ToolbarState {
  const ui = $state<ToolbarState>({ bold: false, italic: false, strike: false, code: false, heading: 0 });
  return ui;
}
