import { useState } from 'react'
import { Face } from '@/components/face'
import { AlertCircleIcon, ChevronDownIcon, ChevronRightIcon, EditIcon, MoreHorizontalIcon, PlusIcon, SearchIcon } from '@/components/icons'
import { Logo } from '@/components/logo'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from '@/components/ui/sidebar'
import { Spinner } from '@/components/ui/spinner'
import { setTheme, useTheme } from '@/lib/theme'
import { cn } from '@/lib/utils'
import { assistants, type Chat, type Project } from '@/mock/data'
import type { Mock } from '@/mock/use-mock'

const limit = 5

export function AppSidebar({ mock, onSearch }: { mock: Mock; onSearch: () => void }) {
  const { setOpenMobile } = useSidebar()
  const theme = useTheme()
  const [listed, setListed] = useState(true)
  const [expanded, setExpanded] = useState<Record<string, boolean>>({ callosum: true })
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const open = (id: string) => {
    mock.open(id)
    setOpenMobile(false)
  }

  return (
    <Sidebar>
      <SidebarHeader className="gap-3 p-3">
        <div className="flex h-9 items-center gap-2 pl-2">
          <Logo className="size-5" />
          <span className="font-semibold tracking-tight">Callosum</span>
          <Button variant="ghost" size="icon" className="ml-auto text-muted-foreground" aria-label="Search" onClick={onSearch}><SearchIcon /></Button>
        </div>
        <Button variant="outline" size="lg" className="raised h-10 justify-start gap-2.5 rounded-xl bg-card px-3 hover:bg-card/60" onClick={() => open('new')}><EditIcon />New chat</Button>
      </SidebarHeader>

      <SidebarContent className="gap-4">
        <SidebarGroup className="px-3">
          <Label>Assistants</Label>
          <SidebarMenu className="gap-0.5">
            {assistants.map(assistant => {
              const chat = mock.chats.find(item => item.id === assistant.id)!
              const status = !mock.online ? 'Offline' : chat.question ? 'Needs a decision from you' : chat.status === 'running' ? chat.preview : 'Ready'
              return (
                <SidebarMenuItem key={assistant.id}>
                  <SidebarMenuButton isActive={mock.selected === assistant.id} onClick={() => open(assistant.id)} className="h-13 gap-3 rounded-xl px-2">
                    <Face id={assistant.id} state={mock.online ? 'idle' : 'sleeping'} className="size-9" />
                    <span className="min-w-0 flex-1 leading-5">
                      <span className="block font-medium">{assistant.name}</span>
                      <span className={cn('fade-end block text-[13px] leading-4.5 font-normal text-muted-foreground', mock.online && chat.question && 'assistant-ink')} style={{ '--assistant': assistant.color } as React.CSSProperties}>{status}</span>
                    </span>
                    {mock.online && chat.status === 'running' && <Spinner />}
                  </SidebarMenuButton>
                </SidebarMenuItem>
              )
            })}
          </SidebarMenu>
        </SidebarGroup>

        <SidebarGroup className="px-3">
          <div className="group/projects flex items-center">
            <button onClick={() => setListed(!listed)} aria-expanded={listed} className="flex h-8 flex-1 items-center gap-1 rounded-md px-2 text-[13px] font-medium text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
              Projects
              <ChevronDownIcon className={cn('size-3 transition-transform', !listed && '-rotate-90')} />
            </button>
            <Actions className="group-hover/projects:opacity-100 group-focus-within/projects:opacity-100">
              <Menu label="Project list options">
                <DropdownMenuItem onClick={() => setExpanded(Object.fromEntries(mock.projects.map(item => [item.id, true])))}>Open all</DropdownMenuItem>
                <DropdownMenuItem onClick={() => setExpanded({})}>Close all</DropdownMenuItem>
              </Menu>
              <Button variant="ghost" size="icon-xs" aria-label="Add project" onClick={() => setAdding(true)}><PlusIcon /></Button>
            </Actions>
          </div>
          {listed && mock.projects.map(project => (
            <ProjectGroup
              key={project.id}
              project={project}
              chats={mock.chats.filter(chat => chat.projectId === project.id)}
              selected={mock.selected}
              online={mock.online}
              open={expanded[project.id] ?? false}
              onToggle={() => setExpanded(all => ({ ...all, [project.id]: !all[project.id] }))}
              onOpen={open}
              onRemove={() => mock.removeProject(project.id)}
            />
          ))}
        </SidebarGroup>

        <SidebarGroup className="px-3">
          <Label>Chats</Label>
          <SidebarMenu>
            {mock.chats.filter(chat => chat.kind === 'plain').map(chat => <ChatRow key={chat.id} chat={chat} active={mock.selected === chat.id} online={mock.online} onOpen={open} />)}
          </SidebarMenu>
        </SidebarGroup>
      </SidebarContent>

      <SidebarFooter className="p-3">
        <DropdownMenu>
          <DropdownMenuTrigger render={<SidebarMenuButton className="h-9 gap-3" />}>
            <span className={cn('mx-1 size-2 rounded-full', mock.online ? 'bg-emerald-500' : 'border-2 border-muted-foreground')} />
            MiniPC
            <span className="ml-auto text-xs text-muted-foreground">{mock.online ? 'Connected' : 'Offline'}</span>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="start" className="w-56">
            <DropdownMenuItem onClick={mock.toggleHost}>{mock.online ? 'Preview offline state' : 'Reconnect'}</DropdownMenuItem>
            <DropdownMenuItem onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}>{theme === 'dark' ? 'Use light theme' : 'Use dark theme'}</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarFooter>

      <Dialog open={adding} onOpenChange={setAdding}>
        <DialogContent>
          <DialogHeader><DialogTitle>Add project</DialogTitle></DialogHeader>
          <form className="flex gap-2" onSubmit={event => {
            event.preventDefault()
            if (!name.trim()) return
            mock.addProject(name.trim())
            setName('')
            setAdding(false)
          }}>
            <Input autoFocus aria-label="Project name" placeholder="Name" value={name} onChange={event => setName(event.currentTarget.value)} />
            <Button type="submit" disabled={!name.trim()}>Add</Button>
          </form>
        </DialogContent>
      </Dialog>
    </Sidebar>
  )
}

function Label({ children }: { children: React.ReactNode }) {
  return <h2 className="flex h-8 items-center px-2 text-[13px] font-medium text-muted-foreground">{children}</h2>
}

function Actions({ className, children }: { className?: string; children: React.ReactNode }) {
  return <div className={cn('flex shrink-0 gap-0.5 pr-1 text-muted-foreground transition-opacity has-aria-expanded:opacity-100 md:opacity-0', className)}>{children}</div>
}

function Menu({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<Button variant="ghost" size="icon-xs" aria-label={label} />}><MoreHorizontalIcon /></DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-44">{children}</DropdownMenuContent>
    </DropdownMenu>
  )
}

type ProjectProps = {
  project: Project
  chats: Chat[]
  selected: string
  online: boolean
  open: boolean
  onToggle: () => void
  onOpen: (id: string) => void
  onRemove: () => void
}

function ProjectGroup({ project, chats, selected, online, open, onToggle, onOpen, onRemove }: ProjectProps) {
  const [all, setAll] = useState(false)
  return (
    <div>
      <div className="group/project flex h-8.5 items-center rounded-lg hover:bg-sidebar-accent">
        <button onClick={onToggle} aria-expanded={open} className="flex h-full min-w-0 flex-1 items-center gap-2 rounded-md px-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <ChevronRightIcon className={cn('size-3.5 shrink-0 text-muted-foreground transition-transform', open && 'rotate-90')} />
          <span className="truncate">{project.name}</span>
        </button>
        <Actions className="group-hover/project:opacity-100 group-focus-within/project:opacity-100">
          <Menu label={`Options for ${project.name}`}><DropdownMenuItem onClick={onRemove}>Remove from list</DropdownMenuItem></Menu>
          <Button variant="ghost" size="icon-xs" aria-label={`New chat in ${project.name}`} onClick={() => onOpen(`new/${project.id}`)}><PlusIcon /></Button>
        </Actions>
      </div>
      {open && (
        <SidebarMenu>
          {(all ? chats : chats.slice(0, limit)).map(chat => <ChatRow key={chat.id} nested chat={chat} active={selected === chat.id} online={online} onOpen={onOpen} />)}
          {chats.length === 0 && <li className="flex h-8 items-center pl-7.5 text-sm text-muted-foreground">No chats yet</li>}
          {chats.length > limit && (
            <li><button onClick={() => setAll(!all)} className="flex h-8 w-full items-center rounded-md pl-7.5 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">{all ? 'Show less' : 'Show more'}</button></li>
          )}
        </SidebarMenu>
      )}
    </div>
  )
}

function ChatRow({ chat, active, online, nested, onOpen }: { chat: Chat; active: boolean; online: boolean; nested?: boolean; onOpen: (id: string) => void }) {
  return (
    <SidebarMenuItem>
      <SidebarMenuButton isActive={active} onClick={() => onOpen(chat.id)} className={cn('h-8.5 rounded-lg text-sidebar-foreground/85 data-active:font-normal', nested && 'pl-7.5')}>
        <span className="fade-end min-w-0 flex-1">{chat.title}</span>
        {online && chat.status === 'running' && <Spinner />}
        {chat.status === 'failed' && <AlertCircleIcon role="img" aria-label="Failed" className="text-destructive" />}
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}
