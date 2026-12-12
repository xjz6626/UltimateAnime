<template>
  <!-- 图标内容来自 icons.js 内置常量，不含任何用户输入，v-html 安全 -->
  <svg class="ua-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false" v-html="body"></svg>
</template>

<script setup>
import { computed } from 'vue'
import { ICONS } from './icons.js'

const props = defineProps({ name: { type: String, required: true } })
const body = computed(() => ICONS[props.name] ?? '')
</script>
