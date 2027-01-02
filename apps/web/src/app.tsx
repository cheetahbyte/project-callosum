import { Settings } from '@/components/settings'
import { useThreadNotifications } from '@/lib/sounds'
import { useEffect, useState } from 'react'
import { flushSync } from 'react-dom'
import { Agentation } from 'agentation'
import { ActivityPanel } from '@/components/activity-panel'
import { AppSidebar } from '@/components/app-sidebar'
import { ChangesView } from '@/components/changes-view'
import { Conversation } from '@/components/conversation'
import { Face } from '@/components/face'
import { ChevronRightIcon, SidebarRightIcon } from '@/components/icons'
import { NewChat } from '@/components/new-chat'
import { SubagentsDock, SubagentsPanel } from '@/components/subagents-panel'
import { Button } from '@/components/ui/button'
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from '@/components/ui/command'
import { Sheet, SheetContent, SheetDescription, SheetTitle } from '@/components/ui/sheet'
import { SidebarInset, SidebarProvider, SidebarTrigger } from '@/components/ui/sidebar'
import { Spinner } from '@/components/ui/spinner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import { useLive } from '@/live/use-live'
import { useMock } from '@/mock/use-mock'

const useStore = import.meta.env.MODE === 'live' ? useLive : useMock

export function App() {
  const store = useStore()
  const settings = store.selected === 'settings'
  const [searching, setSearching] = useState(false)
  const [panel, setPanel] = useState(false)
  const [sheet, setSheet] = useState(false)
  const [subagentsOpen, setSubagentsOpen] = useState(false)
  const [subagentsSheet, setSubagentsSheet] = useState(false)
  const [selectedSubagentId, setSelectedSubagentId] = useState<string | null>(null)

  const showingChanges = !store.selected.startsWith('new') && store.selected.endsWith('/changes')
  const chatId = showingChanges ? store.selected.slice(0, -'/changes'.length) : store.selected
  const chat = store.chats.find(item => item.id === chatId)
  useThreadNotifications(
    store.online && !store.empty && !showingChanges ? chat : undefined,
    store.sample,
    settings ? 'Settings' : chat?.title || 'New chat',
    store.selected,
  )
  const assistant = store.assistants.find(item => item.id === chat?.assistantId)
  const project = store.projects.find(item => item.id === chat?.projectId)
  const subagents = chat?.subagents ?? []
  const hasSubagents = subagents.length > 0 && !assistant && !showingChanges
  const activeSubagentId = selectedSubagentId && subagents.some(item => item.id === selectedSubagentId) ? selectedSubagentId : null

  useEffect(() => {
    const toggle = (event: KeyboardEvent) => {
      if (event.key !== 'k' || !(event.metaKey || event.ctrlKey)) return
      event.preventDefault()
      setSearching(open => !open)
    }
    addEventListener('keydown', toggle)
    return () => removeEventListener('keydown', toggle)
  }, [])

  const togglePanel = () => {
    if (!matchMedia('(min-width: 1024px)').matches) return setSheet(true)
    const toggle = () => flushSync(() => setPanel(open => !open))
    if (!document.startViewTransition || matchMedia('(prefers-reduced-motion: reduce)').matches) toggle()
    else document.startViewTransition(toggle)
  }

  const toggleSubagents = () => {
    if (!matchMedia('(min-width: 1024px)').matches) return setSubagentsSheet(open => !open)
    setSubagentsOpen(open => !open)
  }

  const inspectSubagent = (id: string | null) => {
    setSelectedSubagentId(id)
    if (!matchMedia('(min-width: 1024px)').matches) return setSubagentsSheet(true)
    setSubagentsOpen(true)
  }

  return (
    <TooltipProvider>
      <SidebarProvider className="h-svh min-h-0" style={{ '--sidebar-width': '17rem', '--assistant': assistant?.color } as React.CSSProperties}>
        <AppSidebar store={store} onSearch={() => setSearching(true)} />
        <SidebarInset className="min-w-0 overflow-hidden">
          {settings ? <Settings /> : <>
          <div className="flex min-h-0 flex-1">
            <div className="relative flex min-w-0 flex-1">
              {showingChanges && chat ? (
                <ChangesView chat={chat} project={project} onBack={() => store.open(chat.id)} />
              ) : (
                <>
                  <header className="pointer-events-none absolute inset-x-0 top-0 z-10 flex h-20 items-start gap-2 bg-linear-to-b from-background from-35% to-transparent p-3 *:pointer-events-auto">
                    <SidebarTrigger className="size-8 rounded-full text-muted-foreground" />
                    {chat && !assistant && (
                      <h1 className="flex h-8 min-w-0 items-center gap-2 text-sm">
                        {project && <><span className="hidden text-muted-foreground sm:inline">{project.name}</span><span className="hidden text-muted-foreground/50 sm:inline">/</span></>}
                        <span className="truncate font-medium">{chat.title}</span>
                      </h1>
                    )}
                    {chat && assistant && (
                      <button onClick={togglePanel} aria-label={`About ${assistant.name}`} className={cn('group absolute top-3 left-1/2 flex -translate-x-1/2 flex-col items-center outline-none', panel && 'lg:hidden')}>
                        {!chat.question && <Face live assistant={assistant} state={!store.online ? 'sleeping' : chat.status === 'running' ? 'working' : 'idle'} className="assistant-face -mb-1.5 size-14" />}
                        <h1 className="raised relative flex h-8 items-center gap-1 rounded-full border bg-card pr-2 pl-3 text-[15px] font-medium group-hover:bg-secondary group-focus-visible:ring-3 group-focus-visible:ring-ring/50">
                          {assistant.name}
                          <ChevronRightIcon className="size-3 text-muted-foreground" />
                        </h1>
                      </button>
                    )}
                  </header>
                  {store.empty
                    ? <Empty text={store.empty} />
                    : chat
                    ? (
                      <Conversation
                        key={chat.id}
                        chat={chat}
                        store={store}
                        selectedSubagentId={activeSubagentId}
                        onInspectSubagent={inspectSubagent}
                        aboveComposer={hasSubagents && !subagentsOpen ? (
                          <SubagentsDock
                            subagents={subagents}
                            onInspect={id => inspectSubagent(id)}
                            onOpenSidebar={() => inspectSubagent(null)}
                          />
                        ) : undefined}
                      />
                    )
                    : <NewChat key={store.selected} projectId={store.selected.split('/')[1]} store={store} />}
                </>
              )}
            </div>
            {chat && assistant && panel && <ActivityPanel assistant={assistant} chat={chat} chats={store.chats} online={store.online} onOpen={store.open} className="hidden w-85 shrink-0 border-l lg:block" />}
            {chat && hasSubagents && subagentsOpen && (
              <SubagentsPanel
                chat={chat}
                project={project}
                chats={store.chats}
                subagents={subagents}
                selectedId={activeSubagentId}
                onSelect={setSelectedSubagentId}
                onOpenChat={store.open}
                onOpenChanges={() => store.open(`${chat.id}/changes`)}
                className="hidden w-85 shrink-0 border-l lg:flex"
              />
            )}
          </div>
          {assistant && (
            <Button variant="ghost" size="icon" aria-label="Activity" aria-pressed={panel} className="absolute top-3 right-3 z-20 hidden rounded-full text-muted-foreground aria-pressed:bg-accent lg:inline-flex" onClick={togglePanel}><SidebarRightIcon /></Button>
          )}
          {hasSubagents && (
            <Button variant="ghost" size="icon" aria-label="Summary" aria-pressed={subagentsOpen} className="absolute top-3 right-3 z-20 rounded-full text-muted-foreground aria-pressed:bg-accent" onClick={toggleSubagents}><SidebarRightIcon /></Button>
          )}
          </>}
        </SidebarInset>
      </SidebarProvider>
      {chat && assistant && (
        <Sheet open={sheet} onOpenChange={setSheet}>
          <SheetContent className="w-85 gap-0 p-0 lg:hidden" style={{ '--assistant': assistant.color } as React.CSSProperties}>
            <SheetTitle className="sr-only">{assistant.name}</SheetTitle>
            <SheetDescription className="sr-only">Activity and memory</SheetDescription>
            <ActivityPanel assistant={assistant} chat={chat} chats={store.chats} online={store.online} onOpen={id => {
              setSheet(false)
              store.open(id)
            }} />
          </SheetContent>
        </Sheet>
      )}
      {chat && hasSubagents && (
        <Sheet open={subagentsSheet} onOpenChange={setSubagentsSheet}>
          <SheetContent className="w-85 gap-0 p-0 lg:hidden" showCloseButton={false}>
            <SheetTitle className="sr-only">Summary</SheetTitle>
            <SheetDescription className="sr-only">Summary and subagents for this conversation</SheetDescription>
            <SubagentsPanel
              chat={chat}
              project={project}
              chats={store.chats}
              subagents={subagents}
              selectedId={activeSubagentId}
              onSelect={setSelectedSubagentId}
              onOpenChat={id => {
                setSubagentsSheet(false)
                store.open(id)
              }}
              onOpenChanges={() => {
                setSubagentsSheet(false)
                store.open(`${chat.id}/changes`)
              }}
            />
          </SheetContent>
        </Sheet>
      )}
      {import.meta.env.DEV && <Agentation endpoint="http://localhost:4747" />}
      <CommandDialog open={searching} onOpenChange={setSearching} className="sm:max-w-lg" title="Search" description="Find a chat or assistant">
        <Command>
          <CommandInput placeholder="Search chats" />
          <CommandList>
            <CommandEmpty>Nothing found</CommandEmpty>
            <CommandGroup>
              {store.chats.map(item => (
                <CommandItem key={item.id} value={`${item.title} ${item.id}`} onSelect={() => {
                  store.open(item.id)
                  setSearching(false)
                }}>{item.title}</CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </CommandDialog>
    </TooltipProvider>
  )
}

function Empty({ text }: { text: string }) {
  return (
    <div className="flex flex-1 items-center justify-center px-5 text-sm text-muted-foreground">
      {text === 'loading' ? <Spinner aria-label="Loading" /> : <p role="status">{text}</p>}
    </div>
  )
}
