package common

import "github.com/gin-gonic/gin"

func WriteJSON(c *gin.Context, status int, body any) { c.JSON(status, body) }

func APIErrorResponse(c *gin.Context, status int, code, message, toolID string) {
	detail := struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		ToolID  string `json:"toolId,omitempty"`
	}{code, message, toolID}
	WriteJSON(c, status, gin.H{"error": detail})
}
