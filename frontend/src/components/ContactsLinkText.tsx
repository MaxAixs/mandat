import { CONTACTS_LINK_LABEL, CONTACTS_LINK_MARK, CONTACTS_PATH } from '@/constants/contacts'

// Static page text with every CONTACTS_LINK_MARK replaced by a link to the contacts page.
export default function ContactsLinkText({ text }: { text: string }) {
  return text.split(CONTACTS_LINK_MARK).map((part, index) => (
    <span key={index}>
      {index > 0 && (
        <a href={CONTACTS_PATH} className="text-mandat-red-bright underline-offset-4 hover:underline">
          {CONTACTS_LINK_LABEL}
        </a>
      )}
      {part}
    </span>
  ))
}
