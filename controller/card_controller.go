package controller

import (
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/konrad2002/tmate-server/auth"
	"github.com/konrad2002/tmate-server/dto"
	"github.com/konrad2002/tmate-server/model"
	"github.com/konrad2002/tmate-server/service"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"net/http"
)

type CardController struct {
	cardService service.CardService
	userService service.UserService
}

func NewCardController(cardService service.CardService, userService service.UserService) CardController {
	return CardController{
		cardService: cardService,
		userService: userService,
	}
}

func (cc *CardController) RegisterRoutes(rg *gin.RouterGroup) {
	router := rg.Group("/card/")

	// public: Google Wallet fetches the logo from here
	router.GET("logo.png", cc.getLogo)

	router.Use(auth.HandlerFunc(&cc.userService))

	router.GET("member/:id", cc.getStatus)
	router.GET("member/:id/apple", cc.downloadApplePass)
	router.GET("member/:id/google", cc.getGoogleSaveUrl)
}

// memberRequest checks the permission and parses the member id. ok=false means the response was already written.
func (cc *CardController) memberRequest(c *gin.Context) (primitive.ObjectID, dto.UserInfoDto, bool) {
	u, exists := c.Get("currentUser")
	user, isUser := u.(dto.UserInfoDto)
	if !exists || !isUser || user.Permissions.MemberAdmin < model.PermissionLevelRead {
		c.IndentedJSON(http.StatusForbidden, gin.H{"message": "no read member permissions"})
		return primitive.NilObjectID, dto.UserInfoDto{}, false
	}

	id, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.IndentedJSON(http.StatusBadRequest, gin.H{"message": "given id was not of type ObjectID"})
		return primitive.NilObjectID, dto.UserInfoDto{}, false
	}
	return id, user, true
}

func (cc *CardController) getLogo(c *gin.Context) {
	file := cc.cardService.GoogleLogoFile()
	if file == "" {
		c.Status(http.StatusNotFound)
		return
	}
	c.File(file)
}

func (cc *CardController) getStatus(c *gin.Context) {
	id, _, ok := cc.memberRequest(c)
	if !ok {
		return
	}

	status, err := cc.cardService.GetStatus(id)
	if err != nil {
		fmt.Println(err.Error())
		c.IndentedJSON(http.StatusInternalServerError, gin.H{"message": err.Error()})
		return
	}

	c.IndentedJSON(http.StatusOK, status)
}

func (cc *CardController) downloadApplePass(c *gin.Context) {
	id, user, ok := cc.memberRequest(c)
	if !ok {
		return
	}

	pass, cardId, err := cc.cardService.BuildApplePass(id, user.Identifier)
	if err != nil {
		fmt.Println(err.Error())
		c.IndentedJSON(http.StatusInternalServerError, gin.H{"message": err.Error()})
		return
	}

	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=Mitgliedsausweis_%s.pkpass", cardId))
	c.Data(http.StatusOK, "application/vnd.apple.pkpass", pass)
}

func (cc *CardController) getGoogleSaveUrl(c *gin.Context) {
	id, user, ok := cc.memberRequest(c)
	if !ok {
		return
	}

	url, err := cc.cardService.BuildGoogleSaveUrl(id, user.Identifier)
	if err != nil {
		fmt.Println(err.Error())
		c.IndentedJSON(http.StatusInternalServerError, gin.H{"message": err.Error()})
		return
	}

	c.IndentedJSON(http.StatusOK, gin.H{"url": url})
}
