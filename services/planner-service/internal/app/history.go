package app

import (
	"strings"

	"github.com/MichiSil/ProyectoEstudiario/services/planner-service/internal/domain"
)

// ReviewTopic es el tema de las sesiones de repaso del final del plan. No es
// un tema del examen: no cuenta como estudiado ni como pospuesto.
const ReviewTopic = "Repaso general"

// ExamHistory devuelve, en el orden de las sesiones, los temas de un examen
// que el estudiante ya completó y los que pospuso. Un tema que tiene una
// sesión pospuesta cuenta como pospuesto aunque otra sesión suya esté
// completada: le falta algo, así que vuelve al plan.
func ExamHistory(sessions []domain.Session, examID string) (completed, postponed []string) {
	seenPostponed := map[string]bool{}
	for _, s := range sessions {
		key := TopicKey(s.Topic)
		if s.ExamID != examID || s.Status != domain.SessionPostponed || key == "" || key == TopicKey(ReviewTopic) || seenPostponed[key] {
			continue
		}
		seenPostponed[key] = true
		postponed = append(postponed, strings.TrimSpace(s.Topic))
	}
	seenCompleted := map[string]bool{}
	for _, s := range sessions {
		key := TopicKey(s.Topic)
		if s.ExamID != examID || s.Status != domain.SessionCompleted || key == "" || key == TopicKey(ReviewTopic) || seenPostponed[key] || seenCompleted[key] {
			continue
		}
		seenCompleted[key] = true
		completed = append(completed, strings.TrimSpace(s.Topic))
	}
	return completed, postponed
}

// TopicKey compara temas sin importar mayúsculas ni espacios de más.
func TopicKey(topic string) string {
	return strings.ToLower(strings.Join(strings.Fields(topic), " "))
}
