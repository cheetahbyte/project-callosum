import { useState } from 'react'
import { Composer } from '@/components/composer'
import { ChevronDownIcon } from '@/components/icons'
import { Logo } from '@/components/logo'
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import type { Mock } from '@/mock/use-mock'

export function NewChat({ projectId, mock }: { projectId?: string; mock: Mock }) {
  const [target, setTarget] = useState(projectId ?? '')
  const project = mock.projects.find(item => item.id === target)
  return (
    <div className="flex flex-1 flex-col items-center justify-center px-5 pb-[16vh]">
      <Logo className="size-11 text-muted-foreground" />
      <h1 className="mt-5 mb-8 text-center text-2xl font-medium tracking-tight sm:text-[28px]">What should we work on?</h1>
      <div className="w-full max-w-3xl">
        <Composer
          autoFocus
          value={mock.drafts.new ?? ''}
          onChange={text => mock.setDraft('new', text)}
          onSend={text => mock.create(text, project?.id)}
          choice={mock.choices.new ?? {}}
          onChoose={choice => mock.choose('new', choice)}
          disabled={!mock.online}
          placeholder={mock.online ? 'Describe a task' : 'MiniPC is offline'}
        />
        <DropdownMenu>
          <DropdownMenuTrigger className="mt-3 ml-3 flex items-center gap-1.5 rounded-md text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
            {project ? `In ${project.name}` : 'Not in a project'}
            <ChevronDownIcon className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-56">
            <DropdownMenuRadioGroup value={target} onValueChange={setTarget}>
              <DropdownMenuRadioItem value="">Not in a project</DropdownMenuRadioItem>
              {mock.projects.map(item => <DropdownMenuRadioItem key={item.id} value={item.id}>{item.name}</DropdownMenuRadioItem>)}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>
  )
}
