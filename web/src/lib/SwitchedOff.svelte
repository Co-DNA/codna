<script lang="ts">
  import { dateTime, relativeTime } from '$lib/time';
  import type { Automation } from '$lib/types';

  /** Off because CoDNA switched it off for failing, not because its owner
   *  did: said where "Off" is, rather than five runs down its history. On
   *  the list it links to the automation's runs. */
  let { automation: a, href }: { automation: Automation; href?: string } = $props();
</script>

{#if !a.enabled && a.disabled_reason}
  <div class="notice notice-warn switched-off">
    <p>
      {a.disabled_reason}
      {#if a.disabled_at}
        <span class="faint">· <time datetime={a.disabled_at} title={dateTime(a.disabled_at)}>{relativeTime(a.disabled_at)}</time></span>
      {/if}
    </p>
    {#if href}<a class="btn small" {href}>See the runs</a>{/if}
  </div>
{/if}

<style>
  .switched-off { display: flex; gap: var(--space-3); align-items: center; justify-content: space-between; flex-wrap: wrap; }
  .switched-off p { margin: 0; }
</style>
