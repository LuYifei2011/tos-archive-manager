import { createApp } from 'vue'
import { createPreferences, readDesktopThemeCookie } from 'tos-app-core'
import App from './App.vue'
import 'tos-app-ui-kit/style.css'
import './style.css'

const preferences = createPreferences({
  storageKey: 'archive-manager.preferences',
  readTheme: async () => readDesktopThemeCookie(),
  readLanguage: async () => 'zh-CN',
})
preferences.subscribe(({ theme }) => {
  document.documentElement.dataset.theme = theme
})
preferences.start()
createApp(App).mount('#app')
