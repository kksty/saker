import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { WallApp } from './app.tsx'
import './wall.css'

const root = document.getElementById('root')
if (!root) throw new Error('页面缺少 #root，无法挂载作战大屏')
createRoot(root).render(
  <StrictMode>
    <WallApp />
  </StrictMode>,
)
