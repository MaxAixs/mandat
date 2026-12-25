// Package routes holds the URL prefixes shared by handlers and middleware.
// It has no dependencies, so any transport package can import it without cycles.
package httptransport

const (
	// API is the root of every JSON endpoint.
	API = "/api"
	// AdminBase is the root of the staff-only API.
	AdminBase = API + "/admin"
	// AdminNews is the root of the news administration endpoints.
	AdminNews = AdminBase + "/news"
	// AdminAdFormats is the root of the ad format card administration endpoints.
	AdminAdFormats = AdminBase + "/ad-formats"
	// AdminContacts is the root of the contacts administration endpoints.
	AdminContacts = AdminBase + "/contacts"
	// AdminImages is the image archive: the photos kept in the storage, adding and deleting one.
	AdminImages = AdminBase + "/images"
	// Auth is the root of the staff authentication endpoints.
	Auth = API + "/auth"
	// PublicNews is the root of the public news endpoints.
	PublicNews = API + "/news"
	// PublicAdFormats lists the ad format cards of the advertising page.
	PublicAdFormats = API + "/ad-formats"
	// PublicContacts lists the contacts of the contacts page.
	PublicContacts = API + "/contacts"
	// PublicTelegramChannel serves the subscriber count of the Telegram channel.
	PublicTelegramChannel = API + "/telegram/channel"
	// Media serves the photos kept by the server while the cloud storage is unavailable.
	Media = "/media"
	// Health is the root of the liveness and readiness probes.
	Health = "/health"
)
