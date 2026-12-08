package model

import "time"

// SummaryView son los datos de un resumen que salen en las respuestas del
// detalle y del listado (documentDTO del controller), y nada más. Es lo único
// que guarda la caché (ADR-007, actualización del 2026-12-07): no guarda el
// documento de MongoDB, así que tampoco el outbox, el mail del autor, su id de
// usuario, la clave del PDF en MinIO, las claves normalizadas ni los datos de
// moderación.
//
// Sólo se guardan aprobados (RN-24), por eso no tiene el motivo de rechazo.
// AuthorExternalID y AuthorConsumer están porque /v1 le muestra el id externo
// a la API key que registró el documento (ADR-014).
type SummaryView struct {
	ID               string     `json:"id"`
	Title            string     `json:"title"`
	Description      string     `json:"description,omitempty"`
	Category         string     `json:"category"`
	Tags             []string   `json:"tags,omitempty"`
	Status           Status     `json:"status"`
	Source           Source     `json:"source"`
	AuthorName       string     `json:"authorName"`
	AuthorExternalID string     `json:"authorExternalId,omitempty"`
	AuthorConsumer   string     `json:"authorConsumer,omitempty"`
	RatingAverage    float64    `json:"ratingAverage,omitempty"`
	RatingCount      int        `json:"ratingCount,omitempty"`
	ContentType      string     `json:"contentType"`
	SizeBytes        int64      `json:"sizeBytes"`
	PublicFile       bool       `json:"publicFile,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
	PublishedAt      *time.Time `json:"publishedAt,omitempty"`
}

// ViewOf arma la vista de un resumen.
func ViewOf(s Summary) SummaryView {
	return SummaryView{
		ID: s.ID, Title: s.Title, Description: s.Description, Category: s.Category,
		Tags: s.Tags, Status: s.Status, Source: s.Source,
		AuthorName: s.Author.Name, AuthorExternalID: s.Author.ExternalID, AuthorConsumer: s.Author.Consumer,
		RatingAverage: s.Rating.Average, RatingCount: s.Rating.Count,
		ContentType: s.File.ContentType, SizeBytes: s.File.SizeBytes, PublicFile: s.File.Public,
		CreatedAt: s.CreatedAt, PublishedAt: s.PublishedAt,
	}
}

// Summary vuelve a armar un Summary con los datos de la vista, para que el
// controller lo convierta en la respuesta igual que uno leído de MongoDB. Es
// un Summary incompleto (sin autor interno ni archivo en MinIO): sólo sirve
// para mostrarlo, nunca para decidir permisos ni para descargar el PDF.
func (v SummaryView) Summary() Summary {
	return Summary{
		ID: v.ID, Title: v.Title, Description: v.Description, Category: v.Category,
		Tags: v.Tags, Status: v.Status, Source: v.Source,
		Author:    Author{Name: v.AuthorName, ExternalID: v.AuthorExternalID, Consumer: v.AuthorConsumer},
		Rating:    Rating{Average: v.RatingAverage, Count: v.RatingCount},
		File:      FileRef{ContentType: v.ContentType, SizeBytes: v.SizeBytes, Public: v.PublicFile},
		CreatedAt: v.CreatedAt, PublishedAt: v.PublishedAt,
	}
}
