package controller

import (
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/konrad2002/tmate-server/service"
	"net/http"
	"time"
)

// WalletController implements Apple's pass update web service. The routes are public: devices
// authenticate per pass with "Authorization: ApplePass <token>". apple.web_service_url in the wallet config
// must point to <public tMate URL>/api/v1/wallet/apple; Apple appends the /v1/... paths below.
type WalletController struct {
	cardService service.CardService
}

func NewWalletController(cardService service.CardService) WalletController {
	return WalletController{cardService: cardService}
}

func (wc *WalletController) RegisterRoutes(rg *gin.RouterGroup) {
	router := rg.Group("/wallet/apple/v1/")

	router.POST("devices/:device/registrations/:passType/:serial", wc.registerDevice)
	router.DELETE("devices/:device/registrations/:passType/:serial", wc.unregisterDevice)
	router.GET("devices/:device/registrations/:passType", wc.getUpdatedPasses)
	router.GET("passes/:passType/:serial", wc.getPass)
	router.POST("log", wc.log)
}

// walletError maps service errors to the status codes Apple expects.
func walletError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrWalletUnauthorized):
		c.Status(http.StatusUnauthorized)
	case errors.Is(err, service.ErrWalletDisabled):
		c.Status(http.StatusNotFound)
	default:
		fmt.Println("wallet:", err)
		c.Status(http.StatusInternalServerError)
	}
}

func (wc *WalletController) registerDevice(c *gin.Context) {
	var body struct {
		PushToken string `json:"pushToken"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.PushToken == "" {
		c.Status(http.StatusBadRequest)
		return
	}

	created, err := wc.cardService.RegisterDevice(c.Param("device"), c.Param("passType"), c.Param("serial"),
		c.GetHeader("Authorization"), body.PushToken)
	if err != nil {
		walletError(c, err)
		return
	}
	if created {
		c.Status(http.StatusCreated)
	} else {
		c.Status(http.StatusOK)
	}
}

func (wc *WalletController) unregisterDevice(c *gin.Context) {
	err := wc.cardService.UnregisterDevice(c.Param("device"), c.Param("passType"), c.Param("serial"),
		c.GetHeader("Authorization"))
	if err != nil {
		walletError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

func (wc *WalletController) getUpdatedPasses(c *gin.Context) {
	serials, lastUpdated, err := wc.cardService.UpdatedCardIds(c.Param("device"), c.Param("passType"),
		c.Query("passesUpdatedSince"))
	if err != nil {
		walletError(c, err)
		return
	}
	if len(serials) == 0 {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(http.StatusOK, gin.H{"serialNumbers": serials, "lastUpdated": lastUpdated})
}

func (wc *WalletController) getPass(c *gin.Context) {
	pass, modified, err := wc.cardService.LatestPass(c.Param("passType"), c.Param("serial"), c.GetHeader("Authorization"))
	if err != nil {
		walletError(c, err)
		return
	}

	modified = modified.UTC().Truncate(time.Second)
	if since, err := http.ParseTime(c.GetHeader("If-Modified-Since")); err == nil && !modified.After(since) {
		c.Status(http.StatusNotModified)
		return
	}

	c.Header("Last-Modified", modified.Format(http.TimeFormat))
	c.Data(http.StatusOK, "application/vnd.apple.pkpass", pass)
}

// log receives error messages from devices about this web service.
func (wc *WalletController) log(c *gin.Context) {
	var body struct {
		Logs []string `json:"logs"`
	}
	if err := c.ShouldBindJSON(&body); err == nil {
		for _, line := range body.Logs {
			fmt.Println("wallet device log:", line)
		}
	}
	c.Status(http.StatusOK)
}
