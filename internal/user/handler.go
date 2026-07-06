package user

import (
	"net/http"
	"strconv"

	utilerrors "github.com/juanMaAV92/go-utils/v2/errors"
	"github.com/labstack/echo/v4"
)

// Handler defines the HTTP interface for user operations.
type Handler interface {
	Create(c echo.Context) error
	GetByID(c echo.Context) error
	List(c echo.Context) error
}

type handler struct {
	svc Service
}

// NewHandler returns a Handler backed by the given Service.
func NewHandler(svc Service) Handler {
	return &handler{svc: svc}
}

// RegisterRoutes attaches user routes to the provided Echo group.
func RegisterRoutes(g *echo.Group, h Handler) {
	g.POST("/users", h.Create)
	g.GET("/users/:id", h.GetByID)
	g.GET("/users", h.List)
}

func (h *handler) Create(c echo.Context) error {
	var req CreateUserRequest
	if err := c.Bind(&req); err != nil {
		return utilerrors.ErrBadRequest("invalid request body")
	}
	// c.Validate uses the go-utils validator wired in server.New.
	if err := c.Validate(&req); err != nil {
		return err
	}

	res, err := h.svc.Create(c.Request().Context(), req)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, res)
}

func (h *handler) GetByID(c echo.Context) error {
	res, err := h.svc.GetByID(c.Request().Context(), c.Param("id"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, res)
}

func (h *handler) List(c echo.Context) error {
	// Invalid/absent query params fall back to service defaults (Atoi returns 0).
	page, _ := strconv.Atoi(c.QueryParam("page"))
	limit, _ := strconv.Atoi(c.QueryParam("limit"))

	res, err := h.svc.List(c.Request().Context(), page, limit)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, res)
}
