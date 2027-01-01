import { useState } from 'react'
import { Composer } from '@/components/composer'
import { ChevronDownIcon } from '@/components/icons'
import { Logo } from '@/components/logo'
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import type { Store } from '@/store'

export function NewChat({ projectId, store }: { projectId?: string; store: Store }) {
  const [target, setTarget] = useState(projectId ?? '')
  const project = store.projects.find(item => item.id === target)
  return (
    <div className="flex flex-1 flex-col items-center justify-center px-5 pb-[16vh]">
      <Logo className="size-11 text-muted-foreground" />
      <h1 className="mt-5 mb-8 text-center text-2xl font-medium tracking-tight sm:text-[28px]">What should we work on?</h1>
      <div className="w-full max-w-3xl">
        <Composer
          autoFocus
          value={store.drafts.new ?? ''}
          onChange={text => store.setDraft('new', text)}
          onSend={text => store.create(text, project?.id)}
          choice={store.choices.new ?? {}}
          onChoose={choice => store.choose('new', choice)}
          disabled={!store.online}
          placeholder={store.online ? 'Describe a task' : `${store.host} is offline`}
        />
        <DropdownMenu>
          <DropdownMenuTrigger className="mt-3 ml-3 flex items-center gap-1.5 rounded-md text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
            {project ? `In ${project.name}` : 'Not in a project'}
            <ChevronDownIcon className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-56">
            <DropdownMenuRadioGroup value={target} onValueChange={setTarget}>
              <DropdownMenuRadioItem value="">Not in a project</DropdownMenuRadioItem>
              {store.projects.map(item => <DropdownMenuRadioItem key={item.id} value={item.id}>{item.name}</DropdownMenuRadioItem>)}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>
  )
}
