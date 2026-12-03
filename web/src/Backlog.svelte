<script lang="ts">
  // The Backlog view (PRD R4): the ranked list of open tasks. This is its route and its heading; the list arrives with the
  // tasks that follow it. The shell hands every view `csrf` and `param`; this one reads neither yet.
  let {}: { csrf?: string; param?: string } = $props();
</script>

<section aria-labelledby="backlog-heading" class="vh-dense w-full pb-16 md:pb-0" data-testid="backlog-view">
  <h2 id="backlog-heading" class="mb-4 text-xl font-bold">Backlog</h2>
</section>
