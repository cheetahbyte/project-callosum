import { createFileRoute } from '@tanstack/react-router'
import { Assistants } from '../components/Assistants'
import { Away } from '../components/Away'
import { Hero } from '../components/Hero'
import { Recovery } from '../components/Recovery'
import { Start } from '../components/Start'
import { Talk } from '../components/Talk'
import { Trace } from '../components/Trace'

export const Route = createFileRoute('/')({ component: Home })

function Home() {
  return (
    <>
      <a href="#talk" className="skip">Skip to content</a>
      <Hero />
      <main>
        <Talk />
        <Recovery />
        <Trace />
        <Assistants />
        <Away />
      </main>
      <Start />
    </>
  )
}
