// The page behind the link carries the key; localStorage shares it with the other tabs.
localStorage.setItem('key', document.currentScript.dataset.key)
location.replace('/')
