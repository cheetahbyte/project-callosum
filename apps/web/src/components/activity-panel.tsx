import { Face } from '@/components/face'
import { CheckIcon } from '@/components/icons'
import { Spinner } from '@/components/ui/spinner'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { cn } from '@/lib/utils'
import type { Assistant, Chat } from '@/mock/data'

type Props = { assistant: Assistant; chat: Chat; chats: Chat[]; online: boolean; onOpen: (id: string) => void; className?: string }

const tab = 'h-8 flex-none rounded-full px-3.5 after:hidden data-active:bg-accent! data-active:shadow-none!'

export function ActivityPanel({ assistant, chat, chats, online, onOpen, className }: Props) {
  const running = chats.filter(item => item.startedBy === assistant.id && item.status === 'running')
  return (
    <aside aria-label={`${assistant.name}'s activity`} className={cn('overflow-y-auto px-4 pt-14 pb-8', className)}>
      <Face live assistant={assistant} state={!online ? 'sleeping' : chat.status === 'running' ? 'working' : 'idle'} className="assistant-face mx-auto size-20" />
      <h2 className="mt-3 text-center text-xl font-semibold tracking-tight">{assistant.name}</h2>
      {!online && <p className="mt-1 text-center text-xs text-muted-foreground">Showing what was last seen</p>}
      <Tabs defaultValue="activity" className="mt-5 gap-7">
        <TabsList variant="line" className="mx-auto">
          <TabsTrigger value="activity" className={tab}>Activity</TabsTrigger>
          <TabsTrigger value="memory" className={tab}>Memory</TabsTrigger>
        </TabsList>
        <TabsContent value="activity" className="space-y-7">
          {chat.question && (
            <Group title="Needs you"><Row mark={<span className="size-3.5 rounded-full border-[3px] border-(--assistant)" />} title={chat.question.title} /></Group>
          )}
          {running.length > 0 && (
            <Group title="In progress">
              {running.map(item => <Row key={item.id} mark={<Spinner className="size-3.5" />} title={item.title} detail={item.preview ?? 'Working'} onClick={() => onOpen(item.id)} />)}
            </Group>
          )}
          <Group title="Done">
            {assistant.done.map((item, index) => (
              <Row
                key={`${item.title}:${index}`}
                mark={<span className="grid size-3.5 place-items-center rounded-full bg-foreground/25 text-background"><CheckIcon className="size-2.5" /></span>}
                title={item.title}
                detail={item.detail}
              />
            ))}
          </Group>
        </TabsContent>
        <TabsContent value="memory">
          <ul className="space-y-3 px-2 text-sm leading-relaxed">{assistant.memory.length ? assistant.memory.map(item => <li key={item}>{item}</li>) : <li className="text-muted-foreground">Memory is not shown here yet.</li>}</ul>
        </TabsContent>
      </Tabs>
    </aside>
  )
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return <section><h3 className="px-2 pb-1.5 text-[13px] font-medium text-muted-foreground">{title}</h3>{children}</section>
}

function Row({ mark, title, detail, onClick }: { mark: React.ReactNode; title: string; detail?: string; onClick?: () => void }) {
  const content = (
    <>
      <span className="flex h-5 w-4 shrink-0 items-center justify-center">{mark}</span>
      <span className="min-w-0 flex-1 text-sm leading-5">
        <span className="fade-end block font-medium">{title}</span>
        {detail && <span className="fade-end block text-[13px] text-muted-foreground">{detail}</span>}
      </span>
    </>
  )
  return onClick
    ? <button onClick={onClick} className="flex w-full gap-2.5 rounded-xl px-2 py-2 text-left outline-none hover:bg-accent focus-visible:ring-3 focus-visible:ring-ring/50">{content}</button>
    : <div className="flex gap-2.5 px-2 py-2">{content}</div>
}
