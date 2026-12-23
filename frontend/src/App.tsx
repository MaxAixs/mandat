import { Routes, Route } from 'react-router'

import LanguageLayout from '@/i18n/LanguageLayout'
import { DEFAULT_LANG, LANGS } from '@/i18n/langs'

import AuthProvider from '@/components/auth/AuthProvider'
import RequireAuth from '@/components/auth/RequireAuth'

import Home from './pages/Home'
import Admin from './pages/Admin'
import Login from './pages/Login'
import Article from './pages/Article'
import CategoryPage from './pages/Category'
import Feed from './pages/Feed'
import Rules from './pages/Rules'
// TODO: uncomment when the advertising page comes back from moderation.
// import Advertising from './pages/Advertising'
import UnderModeration from './pages/UnderModeration'
import { ADVERTISING_TITLE } from './constants/advertising'
import { SEARCH_PATH } from './constants/search'
import BannerAds from './pages/BannerAds'
import Longreads from './pages/Longreads'
import PartnerMaterials from './pages/PartnerMaterials'
import ClientProjects from './pages/ClientProjects'
import Contacts from './pages/Contacts'
import Search from './pages/Search'
import About from './pages/About'
import EditorialPolicy from './pages/EditorialPolicy'
import NotFound from './pages/NotFound'

// Public pages, mounted once per site language: unprefixed for Ukrainian, under /ru and /en.
function publicRoutes() {
  return (
    <>
      <Route index element={<Home />} />
      <Route path="economics" element={<CategoryPage category="Економіка" />} />
      <Route path="sport" element={<CategoryPage category="Спорт" />} />
      <Route path="international" element={<CategoryPage category="Міжнародні новини" />} />
      <Route path="politics" element={<CategoryPage category="Політика" />} />
      <Route path="regional" element={<CategoryPage category="Регіональні новини" />} />
      <Route path="interview" element={<CategoryPage category="Інтерв'ю" />} />
      <Route path="news" element={<Feed />} />
      <Route path="rules" element={<Rules />} />
      {/* TODO: uncomment when the advertising page comes back from moderation, and drop the UnderModeration route below.
      <Route path="advertising" element={<Advertising />} />
      */}
      <Route path="advertising" element={<UnderModeration title={ADVERTISING_TITLE} />} />
      <Route path="advertising/banners" element={<BannerAds />} />
      <Route path="advertising/longreads" element={<Longreads />} />
      <Route path="advertising/partner-materials" element={<PartnerMaterials />} />
      <Route path="advertising/client-projects" element={<ClientProjects />} />
      <Route path="contacts" element={<Contacts />} />
      <Route path={SEARCH_PATH.slice(1)} element={<Search />} />
      <Route path="about" element={<About />} />
      <Route path="editorial-policy" element={<EditorialPolicy />} />
      <Route path="news/:slug" element={<Article />} />
    </>
  )
}

export default function App() {
  return (
    <AuthProvider>
      <Routes>
        {LANGS.map((lang) => (
          <Route
            key={lang}
            path={lang === DEFAULT_LANG ? '/' : `/${lang}`}
            element={<LanguageLayout lang={lang} />}
          >
            {publicRoutes()}
          </Route>
        ))}
        <Route path="/admin/login" element={<Login />} />
        <Route
          path="/admin"
          element={(
            <RequireAuth>
              <Admin />
            </RequireAuth>
          )}
        />
        {/* Admin routes are unprefixed only; unknown localized admin paths get no public chrome. */}
        <Route path="/:lang/admin" element={<NotFound bare />} />
        <Route path="/:lang/admin/login" element={<NotFound bare />} />
        <Route path="*" element={<NotFound />} />
      </Routes>
    </AuthProvider>
  )
}
