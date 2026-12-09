package app_test

import (
	"context"
	"slices"
	"testing"

	"github.com/MichiSil/ProyectoEstudiario/services/planner-service/internal/app"
	"github.com/MichiSil/ProyectoEstudiario/services/planner-service/internal/domain"
)

func TestExamHistory(t *testing.T) {
	ses := func(exam, topic string, st domain.SessionStatus) domain.Session {
		return domain.Session{ExamID: exam, Topic: topic, Status: st}
	}
	sessions := []domain.Session{
		ses("ex-1", "Integrales", domain.SessionCompleted),
		ses("ex-1", "  integrales ", domain.SessionCompleted), // repetido, con otras mayúsculas
		ses("ex-1", "Series", domain.SessionCompleted),
		ses("ex-1", "Series", domain.SessionPostponed), // pospuesto gana: le falta algo
		ses("ex-1", "Sucesiones", domain.SessionPostponed),
		ses("ex-1", "Límites", domain.SessionPending),
		ses("ex-1", app.ReviewTopic, domain.SessionCompleted), // el repaso no es un tema
		ses("ex-2", "Derivadas", domain.SessionCompleted),     // otro examen
	}

	completed, postponed := app.ExamHistory(sessions, "ex-1")

	if !slices.Equal(completed, []string{"Integrales"}) {
		t.Errorf("completados = %q, se esperaba [Integrales]", completed)
	}
	if !slices.Equal(postponed, []string{"Series", "Sucesiones"}) {
		t.Errorf("pospuestos = %q, se esperaba [Series Sucesiones]", postponed)
	}
}

// SPEC 6.3: al replanificar, lo completado no se vuelve a planificar y lo
// pospuesto va primero.
func TestProposePlan_ReplanificaConElHistorial(t *testing.T) {
	svc, _, exam := setup(t) // temas: Integrales y Series
	ctx := context.Background()

	plan, err := svc.ProposePlan(ctx, "est-1", exam.ID)
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.ConfirmPlan(ctx, "est-1", plan.ID, "clave-historial")
	if err != nil {
		t.Fatal(err)
	}
	var integrales, series string
	for _, s := range res.Sessions {
		switch {
		case s.Topic == "Integrales" && integrales == "":
			integrales = s.ID
		case s.Topic == "Series" && series == "":
			series = s.ID
		}
	}
	if integrales == "" || series == "" {
		t.Fatalf("el plan no tiene sesiones de los dos temas: %+v", res.Sessions)
	}
	if _, err := svc.SetSessionStatus(ctx, "est-1", integrales, domain.SessionCompleted); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetSessionStatus(ctx, "est-1", series, domain.SessionPostponed); err != nil {
		t.Fatal(err)
	}

	again, err := svc.ProposePlan(ctx, "est-1", exam.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Drafts[0].Topic; got != "Series" {
		t.Errorf("la primera sesión es %q; lo pospuesto (Series) tiene que ir primero", got)
	}
	for _, d := range again.Drafts {
		if d.Topic == "Integrales" {
			t.Errorf("Integrales ya está completado y se volvió a planificar: %+v", d)
		}
	}
}
