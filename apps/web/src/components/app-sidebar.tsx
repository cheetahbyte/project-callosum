import { useState } from 'react'
import { Face } from '@/components/face'
import { AlertCircleIcon, ArrowUpRightIcon, CheckIcon, ChevronDownIcon, ChevronRightIcon, CopyIcon, EditIcon, MoreHorizontalIcon, PlusIcon, RefreshIcon, SearchIcon, XIcon } from '@/components/icons'
import { Logo } from '@/components/logo'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from '@/components/ui/sidebar'
import { Spinner } from '@/components/ui/spinner'
import { setTheme, useTheme } from '@/lib/theme'
import { cn } from '@/lib/utils'
import { type Chat, type Project } from '@/mock/data'
import type { Store } from '@/store'

const limit = 5

export function AppSidebar({ store, onSearch }: { store: Store; onSearch: () => void }) {
  const { setOpenMobile } = useSidebar()
  const theme = useTheme()
  const [listed, setListed] = useState(true)
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const [dismissed, setDismissed] = useState<string>()
  const [copied, setCopied] = useState(false)
  const [restartError, setRestartError] = useState<string>()
  const open = (id: string) => {
    store.open(id)
    setOpenMobile(false)
  }
  const info = store.info
  const showUpdateCard = !!info && (info.updatePending || (info.updateAvailable && !!info.latestVersion && dismissed !== info.latestVersion))
  const copyUpgrade = () => {
    void navigator.clipboard?.writeText('brew upgrade callosum')
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }
  const triggerRestart = async () => {
    setRestartError(undefined)
    const err = await store.restartHost()
    if (err) setRestartError(err)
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
        {store.assistants.length > 0 && <SidebarGroup className="px-3">
          <Label>Assistants</Label>
          <SidebarMenu className="gap-0.5">
            {store.assistants.map(assistant => {
              const chat = store.chats.find(item => item.id === assistant.id)!
              const status = !store.online ? 'Offline' : chat.question ? 'Needs a decision from you' : chat.status === 'running' ? chat.preview : 'Ready'
              return (
                <SidebarMenuItem key={assistant.id}>
                  <SidebarMenuButton isActive={store.selected === assistant.id} onClick={() => open(assistant.id)} className="h-13 gap-3 rounded-xl px-2">
                    <Face assistant={assistant} state={store.online ? 'idle' : 'sleeping'} className="size-9" />
                    <span className="min-w-0 flex-1 leading-5">
                      <span className="block font-medium">{assistant.name}</span>
                      <span className={cn('fade-end block text-[13px] leading-4.5 font-normal text-muted-foreground', store.online && chat.question && 'assistant-ink')} style={{ '--assistant': assistant.color } as React.CSSProperties}>{status}</span>
                    </span>
                    {store.online && chat.status === 'running' && <Spinner />}
                  </SidebarMenuButton>
                </SidebarMenuItem>
              )
            })}
          </SidebarMenu>
        </SidebarGroup>}

        <SidebarGroup className="px-3">
          <div className="group/projects flex items-center">
            <button onClick={() => setListed(!listed)} aria-expanded={listed} className="flex h-8 flex-1 items-center gap-1 rounded-md px-2 text-[13px] font-medium text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
              Projects
              <ChevronDownIcon className={cn('size-3 transition-transform', !listed && '-rotate-90')} />
            </button>
            <Actions className="group-hover/projects:opacity-100 group-focus-within/projects:opacity-100">
              <Menu label="Project list options">
                <DropdownMenuItem onClick={() => setExpanded(Object.fromEntries(store.projects.map(item => [item.id, true])))}>Open all</DropdownMenuItem>
                <DropdownMenuItem onClick={() => setExpanded(Object.fromEntries(store.projects.map(item => [item.id, false])))}>Close all</DropdownMenuItem>
              </Menu>
              {store.sample && <Button variant="ghost" size="icon-xs" aria-label="Add project" onClick={() => setAdding(true)}><PlusIcon /></Button>}
            </Actions>
          </div>
          {listed && store.projects.map((project, index) => (
            <ProjectGroup
              key={project.id}
              project={project}
              chats={store.chats.filter(chat => chat.projectId === project.id)}
              selected={store.selected}
              online={store.online}
              open={expanded[project.id] ?? index === 0}
              onToggle={() => setExpanded(all => ({ ...all, [project.id]: !(all[project.id] ?? index === 0) }))}
              onOpen={open}
              onRemove={store.sample ? () => store.removeProject(project.id) : undefined}
            />
          ))}
        </SidebarGroup>

        {(store.sample || store.chats.some(chat => chat.kind === 'plain')) && <SidebarGroup className="px-3">
          <Label>Chats</Label>
          <SidebarMenu>
            {store.chats.filter(chat => chat.kind === 'plain').map(chat => <ChatRow key={chat.id} chat={chat} active={store.selected === chat.id} online={store.online} onOpen={open} />)}
          </SidebarMenu>
        </SidebarGroup>}
      </SidebarContent>

      <SidebarFooter className="gap-2 p-3">
        {showUpdateCard && info && (
          <div className="rounded-xl border border-border/70 bg-card/80 p-2.5 text-xs shadow-xs">
            {info.updatePending ? (
              <div className="space-y-2">
                <div className="flex items-start gap-2">
                  <RefreshIcon className={cn('mt-0.5 size-3.5 shrink-0 text-amber-500', store.restarting && 'animate-spin')} />
                  <div className="min-w-0 flex-1">
                    <div className="font-medium text-foreground">{store.restarting ? 'Restarting host…' : 'Update ready'}</div>
                    <div className="mt-0.5 text-muted-foreground">
                      {restartError ?? 'Host will restart when idle.'}
                    </div>
                  </div>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={store.restarting}
                  onClick={() => void triggerRestart()}
                  className="h-7 w-full rounded-lg text-xs"
                >
                  {store.restarting ? 'Restarting…' : 'Restart now'}
                </Button>
              </div>
            ) : (
              <div className="space-y-2">
                <div className="flex items-center gap-1.5">
                  <span className="size-1.5 shrink-0 rounded-full bg-amber-500" />
                  <span className="truncate font-medium tabular-nums text-foreground">v{info.latestVersion} available</span>
                  <button
                    type="button"
                    aria-label="Dismiss update notice"
                    onClick={() => setDismissed(info.latestVersion)}
                    className="ml-auto -mr-1 rounded-md p-1 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                  >
                    <XIcon className="size-3" />
                  </button>
                </div>
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    onClick={copyUpgrade}
                    className="flex min-w-0 flex-1 items-center justify-between gap-1.5 rounded-lg bg-muted/70 px-2 py-1 font-mono text-[11px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                    title="Copy upgrade command"
                  >
                    <span className="truncate">brew upgrade callosum</span>
                    {copied ? <CheckIcon className="size-3 shrink-0 text-emerald-500" /> : <CopyIcon className="size-3 shrink-0" />}
                  </button>
                  {info.releaseUrl && (
                    <a
                      href={info.releaseUrl}
                      target="_blank"
                      rel="noreferrer"
                      aria-label="View release notes"
                      className="flex shrink-0 items-center justify-center rounded-lg border border-border/70 p-1 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                    >
                      <ArrowUpRightIcon className="size-3.5" />
                    </a>
                  )}
                </div>
              </div>
            )}
          </div>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger render={<SidebarMenuButton className="h-9 gap-2.5" />}>
            <span className={cn('mx-1 size-2 shrink-0 rounded-full', store.online ? 'bg-emerald-500' : 'border-2 border-muted-foreground')} />
            <span className="truncate">{store.host}</span>
            {info?.version && <span className="text-xs tabular-nums text-muted-foreground/80">v{info.version}</span>}
            {!showUpdateCard && (info?.updateAvailable || info?.updatePending) && (
              <span className="size-1.5 shrink-0 rounded-full bg-amber-500" aria-label="Update available" />
            )}
            <span className="ml-auto text-xs text-muted-foreground">{store.online ? 'Connected' : 'Offline'}</span>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="start" className="w-56">
            {info?.version && (
              <>
                <DropdownMenuGroup>
                  <DropdownMenuLabel className="flex items-center justify-between gap-2 font-normal">
                    <span className="tabular-nums">Version v{info.version}</span>
                    {info.updatePending ? (
                      <span className="text-[11px] font-medium text-amber-500">Restart pending</span>
                    ) : info.updateAvailable && info.latestVersion ? (
                      <span className="text-[11px] font-medium tabular-nums text-amber-500">v{info.latestVersion} available</span>
                    ) : (
                      <span className="text-[11px] text-muted-foreground/70">Up to date</span>
                    )}
                  </DropdownMenuLabel>
                  {info.updateAvailable && info.releaseUrl && (
                    <DropdownMenuItem render={<a href={info.releaseUrl} target="_blank" rel="noreferrer" />}>
                      View release notes
                      <ArrowUpRightIcon className="ml-auto size-3.5 text-muted-foreground" />
                    </DropdownMenuItem>
                  )}
                  <DropdownMenuItem disabled={store.restarting} onClick={() => void triggerRestart()}>
                    <RefreshIcon className={cn('size-3.5 text-muted-foreground', store.restarting && 'animate-spin')} />
                    {store.restarting ? 'Restarting host…' : 'Restart host'}
                  </DropdownMenuItem>
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
              </>
            )}
            {(store.sample || !store.online) && <DropdownMenuItem onClick={store.toggleHost}>{store.online ? 'Preview offline state' : 'Reconnect'}</DropdownMenuItem>}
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
            store.addProject(name.trim())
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
  onRemove?: () => void
}

function ProjectGroup({ project, chats, selected, online, open, onToggle, onOpen, onRemove }: ProjectProps) {
  const [all, setAll] = useState(false)
  return (
    <div>
      <div className="group/project flex h-8.5 items-center rounded-lg hover:bg-sidebar-accent">
        <button onClick={onToggle} aria-expanded={open} className="flex h-full min-w-0 flex-1 items-center gap-2 rounded-md px-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <ChevronRightIcon className={cn('size-3.5 shrink-0 text-muted-foreground transition-transform', open && 'rotate-90')} />
          <span className="truncate">{project.name}</span>
          {project.detail && <span className="min-w-0 flex-1 truncate text-left text-xs text-muted-foreground">{project.detail}</span>}
        </button>
        <Actions className="group-hover/project:opacity-100 group-focus-within/project:opacity-100">
          {onRemove && <Menu label={`Options for ${project.name}`}><DropdownMenuItem onClick={onRemove}>Remove from list</DropdownMenuItem></Menu>}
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
