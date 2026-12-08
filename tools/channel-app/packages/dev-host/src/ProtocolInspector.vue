<script setup lang="ts">
// Request/event/resync log. Shows ids, versions, seq/revision and errors;
// never values or credentials.
import { computed, ref } from 'vue'
import { link } from './devLink'

const filter = ref('')
const rows = computed(() => {
  const text = filter.value.trim()
  const list = text ? link.records.filter((record) => JSON.stringify(record).includes(text)) : link.records
  return list.slice(-300).reverse()
})
</script>

<template>
  <section class="card">
    <div class="row">
      <strong>Protocol Inspector</strong>
      <input v-model="filter" placeholder="过滤 clientId / method / topic">
      <span class="muted">{{ link.records.length }} 条</span>
    </div>
    <div class="inspector">
      <table>
        <thead><tr><th>#</th><th>dir</th><th>client</th><th>method/topic</th><th>ctx</th><th>seq</th><th>rev</th><th>ms</th><th>error</th><th>session</th></tr></thead>
        <tbody>
          <tr v-for="record in rows" :key="record.id">
            <td>{{ record.id }}</td>
            <td>{{ record.dir }}</td>
            <td>{{ record.clientId || '' }}</td>
            <td>{{ record.method || record.topic || '' }}</td>
            <td>{{ record.contextVersion ?? '' }}</td>
            <td>{{ record.seq ?? '' }}</td>
            <td>{{ record.revision ?? '' }}</td>
            <td>{{ record.durationMs ?? '' }}</td>
            <td class="bad">{{ record.error || '' }}</td>
            <td class="muted">{{ record.sessionId?.slice(-8) || '' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
