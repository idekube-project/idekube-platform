<script setup lang="ts">
import { SwitchRoot, SwitchThumb } from 'reka-ui'

const model = defineModel<boolean>({ required: true })
</script>

<template>
  <SwitchRoot
    v-model="model"
    class="bg-input data-[state=checked]:bg-primary inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-50"
  >
    <SwitchThumb
      class="bg-card dark:data-[state=checked]:bg-primary-foreground block size-4 translate-x-0.5 rounded-full shadow transition-transform data-[state=checked]:translate-x-4.5"
    />
  </SwitchRoot>
</template>
