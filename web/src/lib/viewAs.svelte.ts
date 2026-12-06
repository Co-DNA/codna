/** Viewing as an agent (docs/adr/0021): a person responsible for an agent sees
 *  the knowledge base as it does -- tree, folders, pages, search -- read only.
 *  Every request carries X-Codna-View-As while it is on; the server answers
 *  the reading routes as the agent and refuses any change. Kept for the tab,
 *  so a reload stays in the view and a new tab does not start in it. */
const KEY = 'codna.viewAs';

export interface ViewedAgent {
  slug: string;
  name: string;
}

function load(): ViewedAgent | null {
  try {
    const raw = sessionStorage.getItem(KEY);
    return raw ? (JSON.parse(raw) as ViewedAgent) : null;
  } catch {
    return null;
  }
}

class ViewAs {
  agent = $state<ViewedAgent | null>(typeof sessionStorage === 'undefined' ? null : load());

  /** Starts the view and reloads, so nothing seen as yourself lingers. */
  start(agent: ViewedAgent) {
    this.agent = agent;
    try {
      sessionStorage.setItem(KEY, JSON.stringify(agent));
    } catch {
      // Without storage the view lasts until a reload, which is still a view.
    }
    location.assign('/');
  }

  /** Ends it, back on the agent's page. */
  stop() {
    const slug = this.agent?.slug;
    this.agent = null;
    try {
      sessionStorage.removeItem(KEY);
    } catch {
      // Nothing kept, nothing to clear.
    }
    location.assign(slug ? `/agent-accounts/${encodeURIComponent(slug)}` : '/');
  }
}

export const viewAs = new ViewAs();
