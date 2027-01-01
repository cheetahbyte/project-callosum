import { useEffect, useState } from 'react'
import { flushSync } from 'react-dom'
import { ActivityPanel } from '@/components/activity-panel'
import { AppSidebar } from '@/components/app-sidebar'
import { Conversation } from '@/components/conversation'
import { Face } from '@/components/face'
import { ChevronRightIcon, SidebarRightIcon } from '@/components/icons'
import { NewChat } from '@/components/new-chat'
import { Button } from '@/components/ui/button'
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from '@/components/ui/command'
import { Sheet, SheetContent, SheetDescription, SheetTitle } from '@/components/ui/sheet'
import { SidebarInset, SidebarProvider, SidebarTrigger } from '@/components/ui/sidebar'
import { TooltipProvider } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import { assistants } from '@/mock/data'
import { useMock } from '@/mock/use-mock'

export function App() {
  const mock = useMock()
  const [searching, setSearching] = useState(false)
  const [panel, setPanel] = useState(false)
  const [sheet, setSheet] = useState(false)
  const chat = mock.chats.find(item => item.id === mock.selected)
  const assistant = assistants.find(item => item.id === chat?.assistantId)
  const project = mock.projects.find(item => item.id === chat?.projectId)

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

  return (
    <TooltipProvider>
      <SidebarProvider className="h-svh min-h-0" style={{ '--sidebar-width': '17rem', '--assistant': assistant?.color } as React.CSSProperties}>
        <AppSidebar mock={mock} onSearch={() => setSearching(true)} />
        <SidebarInset className="min-w-0 overflow-hidden">
          <div className="flex min-h-0 flex-1">
            <div className="relative flex min-w-0 flex-1">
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
                    {!chat.question && <Face live id={assistant.id} state={!mock.online ? 'sleeping' : chat.status === 'running' ? 'working' : 'idle'} className="assistant-face -mb-1.5 size-14" />}
                    <h1 className="raised relative flex h-8 items-center gap-1 rounded-full border bg-card pr-2 pl-3 text-[15px] font-medium group-hover:bg-secondary group-focus-visible:ring-3 group-focus-visible:ring-ring/50">
                      {assistant.name}
                      <ChevronRightIcon className="size-3 text-muted-foreground" />
                    </h1>
                  </button>
                )}
              </header>
              {chat
                ? <Conversation key={chat.id} chat={chat} mock={mock} />
                : <NewChat key={mock.selected} projectId={mock.selected.split('/')[1]} mock={mock} />}
            </div>
            {chat && assistant && panel && <ActivityPanel assistant={assistant} chat={chat} chats={mock.chats} online={mock.online} onOpen={mock.open} className="hidden w-85 shrink-0 border-l lg:block" />}
          </div>
          {assistant && (
            <Button variant="ghost" size="icon" aria-label="Activity" aria-pressed={panel} className="absolute top-3 right-3 z-20 hidden rounded-full text-muted-foreground aria-pressed:bg-accent lg:inline-flex" onClick={togglePanel}><SidebarRightIcon /></Button>
          )}
        </SidebarInset>
      </SidebarProvider>
      {chat && assistant && (
        <Sheet open={sheet} onOpenChange={setSheet}>
          <SheetContent className="w-85 gap-0 p-0 lg:hidden" style={{ '--assistant': assistant.color } as React.CSSProperties}>
            <SheetTitle className="sr-only">{assistant.name}</SheetTitle>
            <SheetDescription className="sr-only">Activity and memory</SheetDescription>
            <ActivityPanel assistant={assistant} chat={chat} chats={mock.chats} online={mock.online} onOpen={id => {
              setSheet(false)
              mock.open(id)
            }} />
          </SheetContent>
        </Sheet>
      )}
      <CommandDialog open={searching} onOpenChange={setSearching} className="sm:max-w-lg" title="Search" description="Find a chat or assistant">
        <Command>
          <CommandInput placeholder="Search chats" />
          <CommandList>
            <CommandEmpty>Nothing found</CommandEmpty>
            <CommandGroup>
              {mock.chats.map(item => (
                <CommandItem key={item.id} value={`${item.title} ${item.id}`} onSelect={() => {
                  mock.open(item.id)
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
