import { useState } from 'react'
import { Composer } from '@/components/composer'
import { ChevronDownIcon } from '@/components/icons'
import { Logo } from '@/components/logo'
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import type { Store } from '@/store'

export function NewChat({ projectId, store }: { projectId?: string; store: Store }) {
  const [target, setTarget] = useState(projectId)
  const selected = target ?? (store.sample ? '' : store.projects[0]?.id ?? '')
  const [separate, setSeparate] = useState(false)
  const project = store.projects.find(item => item.id === selected)
  const ready = store.online && (store.sample || !!project)
  return (
    <div className="flex flex-1 flex-col items-center justify-center px-5 pb-[16vh]">
      <Logo className="size-11 text-muted-foreground" />
      <h1 className="mt-5 mb-8 text-center text-2xl font-medium tracking-tight sm:text-[28px]">What should we work on?</h1>
      <div className="w-full max-w-3xl">
        <Composer
          autoFocus
          value={store.drafts.new ?? ''}
          onChange={text => store.setDraft('new', text)}
          onSend={text => store.create(text, project?.id, !!project?.worktrees && separate)}
          catalog={store.catalog}
          choice={store.choices.new ?? {}}
          onChoose={store.catalog.models.length > 0 ? choice => store.choose('new', choice) : undefined}
          disabled={!ready}
          busy={store.busy}
          placeholder={!store.online ? `${store.host} is offline` : ready ? 'Describe a task' : 'Run callosum in a project folder first'}
        />
        {store.notice && <p role="alert" className="mt-3 px-3 text-sm text-destructive">{store.notice}</p>}
        {ready && <div className="mt-3 ml-3 flex flex-wrap gap-x-5 gap-y-2">
        <DropdownMenu>
          <DropdownMenuTrigger className="flex items-center gap-1.5 rounded-md text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
            {project ? `In ${project.name}` : 'Not in a project'}
            {project?.detail && <span className="text-muted-foreground/70">{project.detail}</span>}
            <ChevronDownIcon className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-56">
            <DropdownMenuRadioGroup value={selected} onValueChange={setTarget}>
              {store.sample && <DropdownMenuRadioItem value="">Not in a project</DropdownMenuRadioItem>}
              {store.projects.map(item => <DropdownMenuRadioItem key={item.id} value={item.id}>{item.name}{item.detail && <span className="truncate text-muted-foreground">{item.detail}</span>}</DropdownMenuRadioItem>)}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
        {project?.worktrees && <DropdownMenu>
          <DropdownMenuTrigger className="flex items-center gap-1.5 rounded-md text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
            {separate ? 'New worktree' : 'Project folder'}
            <ChevronDownIcon className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-64">
            <DropdownMenuRadioGroup value={separate ? 'new' : 'here'} onValueChange={value => setSeparate(value === 'new')}>
              <DropdownMenuRadioItem value="here"><span>Project folder<span className="block text-xs text-muted-foreground">Shared with other agents</span></span></DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="new"><span>New worktree<span className="block text-xs text-muted-foreground">A separate copy of the project</span></span></DropdownMenuRadioItem>
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>}
        </div>}
      </div>
    </div>
  )
}
