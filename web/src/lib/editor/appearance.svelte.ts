import type { Appearance } from './codemirror';

/** How the writer likes markdown shown while writing: as it reads (live), or
 *  as the plain text it is (source). Remembered on this device, as the theme
 *  is. No CodeMirror here: the type import is erased. */
const KEY = 'codna.editor';

function read(): Appearance {
  try {
    return localStorage.getItem(KEY) === 'source' ? 'source' : 'live';
  } catch {
    return 'live';
  }
}

class EditorAppearance {
  value = $state<Appearance>(typeof localStorage === 'undefined' ? 'live' : read());

  toggle() {
    this.value = this.value === 'live' ? 'source' : 'live';
    try {
      localStorage.setItem(KEY, this.value);
    } catch {
      // A preference that is not kept is still applied for now.
    }
  }
}

export const editorAppearance = new EditorAppearance();
