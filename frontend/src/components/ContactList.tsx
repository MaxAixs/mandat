import ContactIcon from '@/components/ContactIcon'
import { CONTACT_TYPE_LABELS } from '@/constants/contacts'
import type { Contact } from '@/types'

interface ContactListProps {
  contacts: Contact[]
}

/** Grid of contact tiles: icon by type, label (or the type name), display text, link. */
export default function ContactList({ contacts }: ContactListProps) {
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {contacts.map((contact) => {
        const external = /^https?:\/\//.test(contact.href)
        return (
          <a
            key={contact.id}
            href={contact.href}
            target={external ? '_blank' : undefined}
            rel={external ? 'noopener noreferrer' : undefined}
            className="group flex items-center gap-[18px] border border-mandat-line bg-mandat-surface p-[18px] no-underline transition-colors hover:border-mandat-red-bright sm:p-[22px]"
          >
            <span className="grid size-11 shrink-0 place-items-center rounded-full border border-mandat-line text-mandat-strong/80 transition-colors group-hover:border-mandat-red-bright group-hover:text-mandat-red-bright">
              <ContactIcon type={contact.type} className="size-[18px]" />
            </span>
            <span className="min-w-0">
              <span className="block text-[13px] text-mandat-muted">
                {contact.label || CONTACT_TYPE_LABELS[contact.type]}
              </span>
              <span className="mt-1 block break-words text-[18px] font-semibold text-mandat-strong md:text-[20px]">
                {contact.display}
              </span>
            </span>
          </a>
        )
      })}
    </div>
  )
}
