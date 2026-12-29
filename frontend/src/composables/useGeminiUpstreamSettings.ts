import { ref } from 'vue'
import { applyGeminiUpstreamProtocol, readGeminiUpstreamProtocol } from '@/utils/geminiUpstreamProtocol'

export function useGeminiUpstreamSettings() {
  const state = ref(readGeminiUpstreamProtocol({}))
  const passthrough = ref(false)

  function reset(credentials: Record<string, unknown> = {}, extra?: Record<string, unknown> | null) {
    state.value = readGeminiUpstreamProtocol(credentials)
    passthrough.value = state.value.protocol === 'gemini' && extra?.gemini_passthrough === true
  }

  function applyCredentials(credentials: Record<string, unknown>, baseURL: string) {
    applyGeminiUpstreamProtocol(credentials, state.value.protocol, state.value.urls, baseURL)
  }

  function applyExtra(extra: Record<string, unknown>) {
    if (state.value.protocol === 'gemini' && passthrough.value) extra.gemini_passthrough = true
    else delete extra.gemini_passthrough
  }

  return { state, passthrough, reset, applyCredentials, applyExtra }
}
