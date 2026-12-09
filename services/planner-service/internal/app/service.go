package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/MichiSil/ProyectoEstudiario/services/planner-service/internal/domain"
)

// Service reúne los casos de uso de planner-service.
type Service struct {
	Repo      PlanRepository
	Generator PlanGenerator
	Clock     Clock
	IDs       IDGenerator
	Metrics   Metrics       // opcional
	Files     MaterialFiles // opcional: sin él, el material no puede tener PDF
}

func (s *Service) CreateSubject(ctx context.Context, sub domain.Subject) (domain.Subject, error) {
	verr := &domain.ValidationError{}
	if strings.TrimSpace(sub.Name) == "" {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "la materia necesita un nombre", SessionIndex: -1})
	}
	if !sub.Difficulty.Valid() {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "la dificultad tiene que ser de 1 a 4", SessionIndex: -1})
	}
	if len(verr.Violations) > 0 {
		return domain.Subject{}, verr
	}
	if sub.Professors == nil {
		sub.Professors = []string{} // en la API se devuelve [] y no null
	}
	sub.ID = s.IDs.NewID()
	return sub, s.Repo.CreateSubject(ctx, sub)
}

func (s *Service) ListSubjects(ctx context.Context, studentID string) ([]domain.Subject, error) {
	return s.Repo.ListSubjects(ctx, studentID)
}

// SubjectPatch son los cambios de una materia. Los campos nil no cambian.
type SubjectPatch struct {
	Name       *string
	Professors *[]string
	Difficulty *domain.Difficulty
}

// UpdateSubject edita el nombre, los profesores o la dificultad de una
// materia propia (RF-04), con las mismas validaciones que al crearla. No toca
// los planes: cambiar la dificultad no desactualiza un plan ya confirmado; el
// estudiante decide si lo rehace (RF-06).
func (s *Service) UpdateSubject(ctx context.Context, studentID, subjectID string, p SubjectPatch) (domain.Subject, error) {
	return s.Repo.UpdateSubject(ctx, studentID, subjectID, func(sub domain.Subject) (domain.Subject, error) {
		if p.Name != nil {
			sub.Name = strings.TrimSpace(*p.Name)
		}
		if p.Professors != nil {
			sub.Professors = cleanList(*p.Professors)
		}
		if p.Difficulty != nil {
			sub.Difficulty = *p.Difficulty
		}
		verr := &domain.ValidationError{}
		if sub.Name == "" {
			verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "la materia necesita un nombre", SessionIndex: -1})
		}
		if !sub.Difficulty.Valid() {
			verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "la dificultad tiene que ser de 1 a 4", SessionIndex: -1})
		}
		if len(verr.Violations) > 0 {
			return sub, verr
		}
		return sub, nil
	})
}

// cleanList saca los espacios de cada elemento y los vacíos.
func cleanList(in []string) []string {
	out := []string{}
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (s *Service) CreateExam(ctx context.Context, e domain.Exam) (domain.Exam, error) {
	if _, err := s.Repo.GetSubject(ctx, e.StudentID, e.SubjectID); err != nil {
		return domain.Exam{}, err // RN-03: sólo sobre materias propias
	}
	verr := &domain.ValidationError{}
	if !e.Type.Valid() {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-05", Message: "tipo de examen inválido", SessionIndex: -1})
	}
	if err := s.checkExamMaterial(ctx, e, verr); err != nil {
		return domain.Exam{}, err
	}
	if e.StartsAt.Before(s.Clock.Now()) {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RN-04", Message: "la fecha del examen no puede estar en el pasado", SessionIndex: -1})
	}
	if len(verr.Violations) > 0 {
		return domain.Exam{}, verr
	}
	e.ID = s.IDs.NewID()
	e.Status = domain.ExamScheduled
	if e.MaterialIDs == nil {
		e.MaterialIDs = []string{}
	}
	return e, s.Repo.CreateExam(ctx, e)
}

// checkExamMaterial valida la modalidad y que el material elegido sea de la
// misma materia y del mismo estudiante (RN-03).
func (s *Service) checkExamMaterial(ctx context.Context, e domain.Exam, verr *domain.ValidationError) error {
	if !e.Modality.Valid() {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-05", Message: "la modalidad tiene que ser teórico, práctico o mixto", SessionIndex: -1})
	}
	if len(e.MaterialIDs) == 0 {
		return nil
	}
	materials, err := s.Repo.ListMaterials(ctx, e.StudentID, e.SubjectID)
	if err != nil {
		return err
	}
	own := make(map[string]bool, len(materials))
	for _, m := range materials {
		own[m.ID] = true
	}
	for _, id := range e.MaterialIDs {
		if !own[id] {
			verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-05", Message: "el material elegido no es de esta materia", SessionIndex: -1})
			break
		}
	}
	return nil
}

// MaxMaterialFileSize es el tamaño máximo del PDF de un material.
const MaxMaterialFileSize = 10 << 20

// UploadedFile es el PDF que se adjunta a un material, ya leído (como máximo
// MaxMaterialFileSize + 1 bytes).
type UploadedFile struct {
	Name        string
	ContentType string
	Data        []byte
}

// AddMaterial carga un teórico o un práctico, sólo con texto, en una materia propia.
func (s *Service) AddMaterial(ctx context.Context, m domain.Material) (domain.Material, error) {
	return s.AddMaterialWithFile(ctx, m, nil)
}

// AddMaterialWithFile carga un material en una materia propia, con un PDF
// opcional de hasta 10 MB. Sólo el título es obligatorio: sin tipo, es un
// teórico. Primero sube el PDF a MinIO y después crea el material: si la base
// falla, se intenta borrar el archivo.
func (s *Service) AddMaterialWithFile(ctx context.Context, m domain.Material, file *UploadedFile) (domain.Material, error) {
	if _, err := s.Repo.GetSubject(ctx, m.StudentID, m.SubjectID); err != nil {
		return domain.Material{}, err // RN-03: sólo en materias propias
	}
	verr := &domain.ValidationError{}
	m.Title = strings.TrimSpace(m.Title)
	m.Content = strings.TrimSpace(m.Content)
	if m.Kind == "" {
		m.Kind = domain.MaterialTheory
	}
	if !m.Kind.Valid() {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "el material tiene que ser teórico o práctico", SessionIndex: -1})
	}
	if m.Title == "" || len([]rune(m.Title)) > 200 {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "el material necesita un título de hasta 200 caracteres", SessionIndex: -1})
	}
	if len([]rune(m.Content)) > 5000 {
		verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "el contenido tiene como máximo 5000 caracteres", SessionIndex: -1})
	}
	if file != nil {
		switch {
		case s.Files == nil:
			return domain.Material{}, domain.ErrUnavailable
		case len(file.Data) > MaxMaterialFileSize:
			verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "el archivo pesa más de 10 MB", SessionIndex: -1})
		case !isPDF(file):
			verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-04", Message: "el archivo tiene que ser un PDF", SessionIndex: -1})
		}
	}
	if len(verr.Violations) > 0 {
		return domain.Material{}, verr
	}
	m.ID = s.IDs.NewID()
	m.CreatedAt = s.Clock.Now()
	m.File = nil
	if file != nil {
		m.File = &domain.MaterialFile{Key: m.ID + ".pdf", FileName: pdfName(file.Name, m.Title), ContentType: "application/pdf", SizeBytes: int64(len(file.Data))}
		if err := s.Files.Put(ctx, m.File.Key, bytes.NewReader(file.Data), m.File.SizeBytes, m.File.ContentType); err != nil {
			return domain.Material{}, err
		}
	}
	if err := s.Repo.CreateMaterial(ctx, m); err != nil {
		if m.File != nil {
			_ = s.Files.Delete(context.WithoutCancel(ctx), m.File.Key)
		}
		return domain.Material{}, err
	}
	return m, nil
}

// isPDF verifica el tipo declarado y el contenido (un PDF empieza con
// "%PDF-"), para que no alcance con cambiarle la extensión a otro archivo.
func isPDF(f *UploadedFile) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(f.ContentType, ";")[0]))
	return ct == "application/pdf" && bytes.HasPrefix(f.Data, []byte("%PDF-"))
}

// pdfName es el nombre sugerido al descargarlo: el del archivo subido o, si no
// vino, el título.
func pdfName(uploaded, title string) string {
	name := strings.TrimSpace(uploaded)
	if name == "" {
		name = title
	}
	name = strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r == '/' || r < 32 {
			return '-'
		}
		return r
	}, name)
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	return name
}

// MaterialFile abre el PDF de un material propio (RN-03). Si el material no
// existe, es de otro estudiante o no tiene archivo, devuelve ErrNotFound.
// Quien lo llama tiene que cerrar el archivo.
func (s *Service) MaterialFile(ctx context.Context, studentID, materialID string) (domain.Material, io.ReadCloser, error) {
	m, err := s.Repo.GetMaterial(ctx, studentID, materialID)
	if err != nil {
		return domain.Material{}, nil, err
	}
	if m.File == nil || s.Files == nil {
		return domain.Material{}, nil, domain.ErrNotFound
	}
	r, err := s.Files.Get(ctx, m.File.Key)
	if err != nil {
		return domain.Material{}, nil, err
	}
	return m, r, nil
}

func (s *Service) ListMaterials(ctx context.Context, studentID, subjectID string) ([]domain.Material, error) {
	if _, err := s.Repo.GetSubject(ctx, studentID, subjectID); err != nil {
		return nil, err
	}
	return s.Repo.ListMaterials(ctx, studentID, subjectID)
}

// DeleteMaterial borra un material propio y su PDF. El archivo se borra después
// del material: si eso falla, queda en el bucket sin nada que lo use, pero
// nadie puede descargarlo.
func (s *Service) DeleteMaterial(ctx context.Context, studentID, materialID string) error {
	m, err := s.Repo.GetMaterial(ctx, studentID, materialID)
	if err != nil {
		return err
	}
	if err := s.Repo.DeleteMaterial(ctx, studentID, materialID); err != nil {
		return err
	}
	if m.File != nil && s.Files != nil {
		_ = s.Files.Delete(context.WithoutCancel(ctx), m.File.Key)
	}
	return nil
}

// examMaterials es el material que entra en el examen: el elegido o, si no
// se eligió ninguno, todo el de la materia.
func (s *Service) examMaterials(ctx context.Context, exam domain.Exam) ([]domain.Material, error) {
	all, err := s.Repo.ListMaterials(ctx, exam.StudentID, exam.SubjectID)
	if err != nil || len(exam.MaterialIDs) == 0 {
		return all, err
	}
	chosen := make(map[string]bool, len(exam.MaterialIDs))
	for _, id := range exam.MaterialIDs {
		chosen[id] = true
	}
	var out []domain.Material
	for _, m := range all {
		if chosen[m.ID] {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *Service) ListExams(ctx context.Context, studentID string) ([]domain.Exam, error) {
	return s.Repo.ListExams(ctx, studentID)
}

// ExamChanges son los campos de un examen que el estudiante puede editar. Los
// nil no cambian. La materia no se cambia: se cancela y se carga otro examen.
type ExamChanges struct {
	Type        *domain.ExamType
	StartsAt    *time.Time
	Topics      *[]string
	Modality    *domain.ExamModality
	MaterialIDs *[]string
}

// UpdateExam edita un examen (RF-06). Si cambia la fecha, los temas, la
// modalidad o el material y el examen tenía un plan confirmado, el plan pasa a
// desactualizado y sus sesiones pendientes quedan marcadas hasta que el
// estudiante replanifique (RN-16).
func (s *Service) UpdateExam(ctx context.Context, studentID, examID string, ch ExamChanges) (domain.Exam, error) {
	now := s.Clock.Now()
	return s.Repo.UpdateExam(ctx, studentID, examID, func(e domain.Exam) (domain.Exam, bool, error) {
		if e.Status == domain.ExamCancelled {
			return e, false, domain.ErrExamCancelled
		}
		before := e
		verr := &domain.ValidationError{}
		if ch.Type != nil {
			if !ch.Type.Valid() {
				verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RF-05", Message: "tipo de examen inválido", SessionIndex: -1})
			}
			e.Type = *ch.Type
		}
		dateChanged := false
		if ch.StartsAt != nil && !ch.StartsAt.Equal(e.StartsAt) {
			if ch.StartsAt.Before(now) {
				verr.Violations = append(verr.Violations, domain.RuleViolation{Rule: "RN-04", Message: "la fecha del examen no puede estar en el pasado", SessionIndex: -1})
			}
			e.StartsAt, dateChanged = *ch.StartsAt, true
		}
		if ch.Topics != nil {
			e.Topics = *ch.Topics
			if e.Topics == nil {
				e.Topics = []string{}
			}
		}
		if ch.Modality != nil {
			e.Modality = *ch.Modality
		}
		if ch.MaterialIDs != nil {
			e.MaterialIDs = *ch.MaterialIDs
			if e.MaterialIDs == nil {
				e.MaterialIDs = []string{}
			}
		}
		if err := s.checkExamMaterial(ctx, e, verr); err != nil {
			return e, false, err
		}
		if len(verr.Violations) > 0 {
			return e, false, verr
		}
		// RN-16: el plan confirmado queda desactualizado si cambia algo con lo
		// que se armó: la fecha, los temas, la modalidad o el material.
		outdated := dateChanged || !slices.Equal(before.Topics, e.Topics) ||
			before.Modality != e.Modality || !slices.Equal(before.MaterialIDs, e.MaterialIDs)
		return e, outdated, nil
	})
}

// Replan deja desactualizado el plan confirmado de un examen a pedido del
// estudiante, aunque el examen no haya cambiado (por ejemplo, porque cambió
// su disponibilidad). Sigue el mismo camino que RN-16: las sesiones siguen en
// el calendario hasta que confirme un plan nuevo, que las reemplaza. Si el
// examen no tiene plan confirmado ni desactualizado, devuelve ErrNoConfirmedPlan.
func (s *Service) Replan(ctx context.Context, studentID, examID string) (domain.Exam, error) {
	e, err := s.Repo.UpdateExam(ctx, studentID, examID, func(e domain.Exam) (domain.Exam, bool, error) {
		if e.Status == domain.ExamCancelled {
			return e, false, domain.ErrExamCancelled
		}
		return e, true, nil
	})
	if err != nil {
		return e, err
	}
	if e.PlanStatus != domain.PlanOutdated {
		return e, domain.ErrNoConfirmedPlan
	}
	return e, nil
}

// DeleteSubject borra una materia (RF-04): sus exámenes se cancelan y sus
// sesiones pendientes se liberan, como al cancelar un examen (RN-17).
func (s *Service) DeleteSubject(ctx context.Context, studentID, subjectID string) error {
	return s.Repo.DeleteSubject(ctx, studentID, subjectID)
}

// CancelExam cancela un examen (RF-06): sus sesiones pendientes se liberan y
// las completadas se conservan como historial (RN-17).
func (s *Service) CancelExam(ctx context.Context, studentID, examID string) (domain.Exam, error) {
	return s.Repo.CancelExam(ctx, studentID, examID)
}

func (s *Service) SetAvailability(ctx context.Context, av domain.Availability) error {
	if err := domain.ValidateSlots(av.Slots); err != nil {
		return err
	}
	if av.MaxDailyMinutes <= 0 || av.PreferredSessionMinutes <= 0 {
		return &domain.ValidationError{Violations: []domain.RuleViolation{{Rule: "RF-07", Message: "la capacidad diaria y la duración de sesión tienen que ser positivas", SessionIndex: -1}}}
	}
	return s.Repo.SaveAvailability(ctx, av)
}

// Availability devuelve la disponibilidad guardada del estudiante (RF-07), o
// ErrAvailabilityNotSet si todavía no la cargó.
func (s *Service) Availability(ctx context.Context, studentID string) (domain.Availability, error) {
	av, err := s.Repo.GetAvailability(ctx, studentID)
	if errors.Is(err, domain.ErrNotFound) {
		return av, domain.ErrAvailabilityNotSet
	}
	return av, err
}

// ProposalLeadTime es lo mínimo que falta para que empiece la primera sesión
// de una propuesta, contado desde que se pide (RN-11 al confirmar).
const ProposalLeadTime = 15 * time.Minute

// ProposePlan pide una propuesta de plan para un examen (RF-08). La propuesta
// se guarda en estado "propuesto" y no reserva nada (RN-08).
func (s *Service) ProposePlan(ctx context.Context, studentID, examID string) (domain.Plan, error) {
	exam, err := s.Repo.GetExam(ctx, studentID, examID)
	if err != nil {
		return domain.Plan{}, err
	}
	if exam.Status == domain.ExamCancelled {
		return domain.Plan{}, domain.ErrExamCancelled
	}
	subject, err := s.Repo.GetSubject(ctx, studentID, exam.SubjectID)
	if err != nil {
		return domain.Plan{}, err
	}
	av, err := s.Repo.GetAvailability(ctx, studentID)
	if err != nil {
		return domain.Plan{}, err
	}
	now := s.Clock.Now()
	all, err := s.Repo.ListBookedSessions(ctx, studentID, now)
	if err != nil {
		return domain.Plan{}, err
	}
	// Las sesiones desactualizadas de este mismo examen se van a reemplazar
	// al confirmar (RN-16): no le quitan lugar a la propuesta nueva.
	booked := make([]domain.Session, 0, len(all))
	for _, b := range all {
		if !(b.Outdated && b.ExamID == examID) {
			booked = append(booked, b)
		}
	}

	materials, err := s.examMaterials(ctx, exam)
	if err != nil {
		return domain.Plan{}, err
	}

	// Los generadores ven el momento actual más ProposalLeadTime: ninguna
	// sesión propuesta empieza antes de que el estudiante tenga tiempo de
	// revisarla y confirmarla. Sin este margen, una propuesta pedida a las
	// 14:59:58 podía empezar a las 15:00 y confirmarla a las 15:00:01 fallaba
	// por RN-11 (lo encontró el test end-to-end del agente por MCP).
	// Lo que ya pasó con las sesiones de este examen (de cualquier fecha): los
	// temas completados no se vuelven a planificar y los pospuestos van primero.
	history, err := s.Repo.ListBookedSessions(ctx, studentID, time.Time{})
	if err != nil {
		return domain.Plan{}, err
	}
	completed, postponed := ExamHistory(history, examID)

	proposal, err := s.Generator.Generate(ctx, ProposalInput{
		Subject: subject, Exam: exam, Availability: av, Now: now.Add(ProposalLeadTime),
		Materials: materials, Booked: booked, CompletedTopics: completed, PostponedTopics: postponed,
	})
	if err != nil {
		return domain.Plan{}, fmt.Errorf("generar propuesta: %w", err)
	}

	plan := domain.Plan{
		ID:          s.IDs.NewID(),
		StudentID:   studentID,
		ExamID:      examID,
		Status:      domain.PlanProposed,
		GeneratedBy: proposal.GeneratedBy,
		Warnings:    proposal.Warnings,
		Drafts:      proposal.Drafts,
		CreatedAt:   now,
	}
	if err := s.Repo.SaveProposal(ctx, plan); err != nil {
		return plan, err
	}
	if s.Metrics != nil {
		s.Metrics.ProposalGenerated(plan.GeneratedBy)
	}
	return plan, nil
}

// ConfirmPlan confirma una propuesta y reserva sus sesiones (RF-09, acción
// principal). Las reglas RN-10 a RN-13 se validan dentro de la transacción
// del repositorio, contra las sesiones reservadas en ese momento; RN-14 y
// RN-15 las garantiza el repositorio con la clave de idempotencia y la
// restricción de un plan confirmado por examen.
func (s *Service) ConfirmPlan(ctx context.Context, studentID, planID, idempotencyKey string) (ConfirmResult, error) {
	res, err := s.confirmPlan(ctx, studentID, planID, idempotencyKey)
	if s.Metrics != nil {
		var verr *domain.ValidationError
		switch {
		case err == nil:
			s.Metrics.PlanConfirmed(ConfirmOK)
		case errors.As(err, &verr):
			s.Metrics.PlanConfirmed(ConfirmRejected)
		default:
			s.Metrics.PlanConfirmed(ConfirmFailed)
		}
	}
	return res, err
}

func (s *Service) confirmPlan(ctx context.Context, studentID, planID, idempotencyKey string) (ConfirmResult, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return ConfirmResult{}, &domain.ValidationError{Violations: []domain.RuleViolation{{Rule: "RN-14", Message: "falta el encabezado Idempotency-Key", SessionIndex: -1}}}
	}
	plan, err := s.Repo.GetPlan(ctx, studentID, planID)
	if err != nil {
		return ConfirmResult{}, err
	}
	exam, err := s.Repo.GetExam(ctx, studentID, plan.ExamID)
	if err != nil {
		return ConfirmResult{}, err
	}
	if exam.Status == domain.ExamCancelled {
		return ConfirmResult{}, domain.ErrExamCancelled
	}
	av, err := s.Repo.GetAvailability(ctx, studentID)
	if err != nil {
		return ConfirmResult{}, err
	}
	now := s.Clock.Now()

	return s.Repo.Confirm(ctx,
		ConfirmRequest{StudentID: studentID, PlanID: planID, IdempotencyKey: idempotencyKey},
		func(booked []domain.Session) error {
			return domain.ValidatePlan(plan.Drafts, exam, av, booked, now)
		})
}

// SetSessionStatus marca una sesión como completada o pospuesta, o deshace
// una completada (RF-11, RN-48, RN-49). Posponer deja el plan del examen
// desactualizado, para que el estudiante lo rehaga con ese tema.
func (s *Service) SetSessionStatus(ctx context.Context, studentID, sessionID string, to domain.SessionStatus) (domain.Session, error) {
	return s.Repo.UpdateSession(ctx, studentID, sessionID, func(cur domain.Session) (domain.Session, bool, error) {
		return cur.ChangeStatus(to)
	})
}

func (s *Service) ListSessions(ctx context.Context, studentID string) ([]domain.Session, error) {
	return s.Repo.ListBookedSessions(ctx, studentID, s.Clock.Now().AddDate(0, 0, -30))
}
